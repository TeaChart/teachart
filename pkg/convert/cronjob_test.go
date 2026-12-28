// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const simpleTask = "restartPolicy: Never\ncontainers:\n- {name: task, image: busybox}"

func cronJobManifest(name, spec, jobSpec, podSpec string) string {
	return fmt.Sprintf(`apiVersion: batch/v1
kind: CronJob
metadata:
  name: %s
spec:
%s
  jobTemplate:
    spec:
%s
      template:
        metadata:
          labels:
            app: %s
        spec:
%s
`, name, indent(spec, 2), indent(jobSpec, 6), name, indent(podSpec, 10))
}

func socketNotice(name string) string {
	return fmt.Sprintf("notice: CronJob %s: service %[1]s-scheduler mounts the Docker socket, which gives it root-equivalent access to the host", name)
}

func schedulerEnv(t *testing.T, r *Result, name string) map[string]string {
	t.Helper()
	require.Contains(t, r.Project.Services, name)
	env := map[string]string{}
	for key, value := range r.Project.Services[name].Environment {
		require.NotNil(t, value, key)
		env[key] = *value
	}
	return env
}

func manifestNames(r *Result) []string {
	names := []string{}
	ext, _ := r.Project.Extensions[kubeKey].(map[string]any)
	manifests, _ := ext["manifests"].([]any)
	for _, item := range manifests {
		m := item.(map[string]any)
		names = append(names, fmt.Sprintf("%s/%s", m["kind"], m["metadata"].(map[string]any)["name"]))
	}
	return names
}

func mountsSocket(svc types.ServiceConfig) bool {
	return slices.ContainsFunc(svc.Volumes, func(v types.ServiceVolumeConfig) bool { return strings.HasSuffix(v.Source, "docker.sock") })
}

func TestCronJobServices(t *testing.T) {
	manifest := cronJobManifest("nightly", `schedule: "* * * * *"`, "", `
terminationGracePeriodSeconds: 5
containers:
- name: task
  image: busybox
  env: [{name: NAME, valueFrom: {fieldRef: {fieldPath: metadata.name}}}]
  livenessProbe: {exec: {command: ["true"]}}
  volumeMounts: [{name: data, mountPath: /data}]
volumes: [{name: data, persistentVolumeClaim: {claimName: backups}}]`)
	r := convertManifest(t, manifest)
	assert.Empty(t, r.Skipped())
	assert.Contains(t, warningStrings(r.Warnings), socketNotice("nightly"))
	assert.Contains(t, warningStrings(r.Warnings), "notice: livenessProbe of service nightly has no effect: Compose does not restart unhealthy tasks of a CronJob")
	require.ElementsMatch(t, []string{"nightly", "nightly-scheduler"}, slices.Collect(maps.Keys(r.Project.Services)))

	composeOnly := types.Extensions{kubeKey: map[string]any{"composeOnly": true}}
	task, scheduler := r.Project.Services["nightly"], r.Project.Services["nightly-scheduler"]
	assert.Equal(t, []string{"cronjob-nightly"}, task.Profiles)
	assert.Equal(t, "no", task.Restart)
	assert.Equal(t, composeOnly, task.Extensions)
	assert.Nil(t, task.HealthCheck)
	assert.Equal(t, "nightly", *task.Environment["NAME"])
	assert.False(t, mountsSocket(task))

	assert.Empty(t, scheduler.Profiles)
	assert.Equal(t, "always", scheduler.Restart)
	assert.Equal(t, composeOnly, scheduler.Extensions)
	assert.Equal(t, schedulerImage, scheduler.Image)
	assert.Nil(t, scheduler.Deploy)
	assert.Equal(t, types.Duration(35*time.Second), *scheduler.StopGracePeriod)
	require.Len(t, scheduler.Volumes, 3)
	assert.Equal(t, "/var/run/docker.sock", scheduler.Volumes[0].Source)
	assert.Equal(t, ".", scheduler.Volumes[1].Source)
	assert.True(t, scheduler.Volumes[1].ReadOnly)
	assert.Equal(t, types.ServiceVolumeConfig{
		Type: "volume", Source: "backups", Target: "/teachart/volumes/backups", ReadOnly: true, Volume: &types.ServiceVolumeVolume{NoCopy: true},
	}, scheduler.Volumes[2])
	env := schedulerEnv(t, r, "nightly-scheduler")
	assert.Equal(t, "cronjob-nightly", env["TASK_PROFILE"])
	assert.Equal(t, "nightly", env["MAIN_SERVICES"])
	assert.Equal(t, "5", env["GRACE_PERIOD_SECONDS"])
	assert.Equal(t, []string{"CronJob/nightly"}, manifestNames(r))

	enabled := reloadCompose(t, r)
	assert.Contains(t, enabled.Services, "nightly-scheduler")
	assert.NotContains(t, enabled.Services, "nightly", "up must not start the task")

	for name, manifest := range map[string]string{
		"CronJob":     cronJobManifest("nightly", "schedule: '@daily'\nsuspend: true", "", simpleTask),
		"Job":         cronJobManifest("nightly", "schedule: '@daily'", "suspend: true", simpleTask),
		"completions": cronJobManifest("nightly", "schedule: '@daily'", "completions: 0", simpleTask),
		"parallelism": cronJobManifest("nightly", "schedule: '@daily'", "parallelism: 0", simpleTask),
	} {
		t.Run("suspended "+name, func(t *testing.T) {
			r := convertManifest(t, manifest)
			assert.Equal(t, []string{socketNotice("nightly")}, warningStrings(r.Warnings))
			require.NotNil(t, r.Project.Services["nightly-scheduler"].Deploy)
			assert.Equal(t, 0, *r.Project.Services["nightly-scheduler"].Deploy.Replicas)
			assert.Equal(t, new(0), r.Project.Services["nightly-scheduler"].Scale)
		})
	}
}

func TestCronJobFields(t *testing.T) {
	const allDays = "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30 31"
	const allMonths, allWeekdays = "1 2 3 4 5 6 7 8 9 10 11 12", "0 1 2 3 4 5 6"
	for schedule, want := range map[string][6]string{
		"*/20 1-3 5,7 2 1":    {"0 20 40", "1 2 3", "5 7", "2", "1", "any"},
		"0 12 * jan-MAR *":    {"0", "12", allDays, "1 2 3", allWeekdays, "all"},
		"30 6 ? * MON-fri":    {"30", "6", allDays, allMonths, "1 2 3 4 5", "all"},
		"30 6 1 * ?":          {"30", "6", "1", allMonths, allWeekdays, "all"},
		"0 0 */10 * sun":      {"0", "0", "1 11 21 31", allMonths, "0", "any"},
		"@daily":              {"0", "0", allDays, allMonths, allWeekdays, "all"},
		"@weekly":             {"0", "0", allDays, allMonths, "0", "all"},
		"5 4 1-31 * 0,1,2-6 ": {"5", "4", allDays, allMonths, allWeekdays, "any"},
	} {
		t.Run(schedule, func(t *testing.T) {
			r := convertManifest(t, cronJobManifest("nightly", fmt.Sprintf("schedule: %q", schedule), "", simpleTask))
			assert.Empty(t, r.Skipped())
			env := schedulerEnv(t, r, "nightly-scheduler")
			got := [6]string{env["MINUTES"], env["HOURS"], env["DAYS"], env["MONTHS"], env["WEEKDAYS"], env["DAY_MATCH"]}
			assert.Equal(t, want, got)
			assert.Equal(t, "UTC", env["TIME_ZONE"])
			assert.Equal(t, "1767225600:0", env["ZONE_OFFSETS"])
		})
	}

	t.Run("time zones", func(t *testing.T) {
		offsets := func(zone string) []string {
			r := convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'\ntimeZone: "+zone, "", simpleTask))
			assert.Empty(t, r.Skipped())
			env := schedulerEnv(t, r, "nightly-scheduler")
			assert.Equal(t, zone, env["TIME_ZONE"])
			return strings.Fields(env["ZONE_OFFSETS"])
		}
		assert.Equal(t, []string{"1767225600:28800"}, offsets("Asia/Shanghai"))
		newYork := offsets("America/New_York")
		assert.Equal(t, []string{"1767225600:-18000", "1772953200:-14400", "1793512800:-18000"}, newYork[:3])
		assert.Len(t, newYork, 1+2*24)
	})

	t.Run("defaults", func(t *testing.T) {
		env := schedulerEnv(t, convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'", "", simpleTask)), "nightly-scheduler")
		assert.Equal(t, []string{"Allow", "6", "", "30"},
			[]string{env["CONCURRENCY_POLICY"], env["BACKOFF_LIMIT"], env["ACTIVE_DEADLINE_SECONDS"], env["GRACE_PERIOD_SECONDS"]})
	})
	t.Run("limits", func(t *testing.T) {
		r := convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'\nconcurrencyPolicy: Replace", "backoffLimit: 0\nactiveDeadlineSeconds: 20\ncompletions: 3\nparallelism: 2", simpleTask))
		env := schedulerEnv(t, r, "nightly-scheduler")
		assert.Equal(t, []string{"Replace", "0", "20"}, []string{env["CONCURRENCY_POLICY"], env["BACKOFF_LIMIT"], env["ACTIVE_DEADLINE_SECONDS"]})
		assert.Equal(t, []string{
			socketNotice("nightly"),
			"skip: skipped completions 3 of CronJob nightly: each run starts the task once",
			"skip: skipped parallelism 2 of CronJob nightly: each run starts the task once",
		}, warningStrings(r.Warnings))
	})

	config := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {mode: full}"
	for name, tc := range map[string]struct{ spec, warning string }{
		"interval":       {`schedule: "@every 1h"`, `schedule "@every 1h" is not supported`},
		"invalid":        {`schedule: "61 * * * *"`, `schedule "61 * * * *" is not supported`},
		"empty":          {`schedule: ""`, `schedule "" is not supported`},
		"zone prefix":    {`schedule: "TZ=UTC 0 0 * * *"`, "must be set in timeZone"},
		"unknown zone":   {"schedule: '@daily'\ntimeZone: Mars/Base", `timeZone "Mars/Base" is not supported`},
		"local zone":     {"schedule: '@daily'\ntimeZone: Local", `timeZone "Local" is not supported`},
		"zone not given": {"schedule: '@daily'\ntimeZone: \"\"", `timeZone "" is not supported`},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, joinDocs(config, cronJobManifest("nightly", tc.spec, "", "containers:\n- {name: task, image: busybox, envFrom: [{configMapRef: {name: settings}}]}")))
			assert.Empty(t, r.Project.Services)
			require.Len(t, r.Warnings, 1)
			require.Len(t, r.Skipped(), 1)
			assert.Contains(t, r.Warnings[0].Message, "skipped CronJob nightly: ")
			assert.Contains(t, r.Warnings[0].Message, tc.warning)
			assert.Equal(t, []string{"ConfigMap/settings", "CronJob/nightly"}, manifestNames(r))
		})
	}
	t.Run("claim of a skipped CronJob", func(t *testing.T) {
		r := convertManifest(t, cronJobManifest("nightly", `schedule: "@every 1h"`, "", "containers: [{name: task, image: busybox, volumeMounts: [{name: v, mountPath: /v}]}]\nvolumes: [{name: v, persistentVolumeClaim: {claimName: data}}]"))
		assert.Empty(t, r.Project.Services)
		require.Contains(t, r.Project.Volumes, "data")
		assert.Equal(t, map[string]any{"claimName": "data", "claim": map[string]any{"namespace": "default", "name": "data"}}, r.Project.Volumes["data"].Extensions[kubeKey])
	})
}

func TestCronJobPodShapes(t *testing.T) {
	t.Run("containers and helper", func(t *testing.T) {
		r := convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'", "", `
securityContext: {runAsUser: 1000, fsGroup: 2000}
initContainers:
- {name: prepare, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
- {name: proxy, image: busybox, restartPolicy: Always}
containers:
- {name: dump, image: busybox, volumeMounts: [{name: work, mountPath: /work}, {name: data, mountPath: /data, subPath: dumps}]}
- {name: upload, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
volumes:
- {name: work, emptyDir: {}}
- {name: data, persistentVolumeClaim: {claimName: backups}}`))
		assert.Empty(t, r.Skipped())
		env := schedulerEnv(t, r, "nightly-scheduler")
		assert.Equal(t, "nightly-dump-volume-permissions nightly-init-prepare nightly-init-proxy", env["INIT_SERVICES"])
		assert.Equal(t, "nightly-init-proxy", env["SIDECAR_SERVICES"])
		assert.Equal(t, "nightly-dump nightly-upload", env["MAIN_SERVICES"])
		assert.Equal(t, "nightly-work", env["RUN_VOLUMES"])
		for _, name := range strings.Fields(env["INIT_SERVICES"] + " " + env["MAIN_SERVICES"]) {
			svc := r.Project.Services[name]
			assert.Equal(t, []string{"cronjob-nightly"}, svc.Profiles, name)
			assert.Equal(t, "no", svc.Restart, name)
			assert.Equal(t, types.Extensions{kubeKey: map[string]any{"composeOnly": true}}, svc.Extensions, name)
		}
		assert.Len(t, r.Project.Services, 6)
		mounts := volumeSources(r.Project.Services["nightly-scheduler"])
		assert.Equal(t, "backups", mounts["/teachart/volumes/backups"])
		assert.NotContains(t, mounts, "/teachart/volumes/nightly-work")
	})

	t.Run("separate emptyDirs", func(t *testing.T) {
		pod := `
containers:
- {name: a, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
- {name: b, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
volumes: [{name: work, emptyDir: {}}]`
		r := convertManifest(t, joinDocs(cronJobManifest("one", "schedule: '@daily'", "", pod), cronJobManifest("two", "schedule: '@daily'", "", pod)))
		assert.Equal(t, "one-work", schedulerEnv(t, r, "one-scheduler")["RUN_VOLUMES"])
		assert.Equal(t, "two-work", schedulerEnv(t, r, "two-scheduler")["RUN_VOLUMES"])
	})

	t.Run("used names", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			cronJobManifest("web", "schedule: '@daily'", "", simpleTask),
			deployment("web", "containers:\n- {name: web, image: nginx}"),
			deployment("web-scheduler", "containers:\n- {name: web, image: nginx}"),
		))
		assert.Equal(t, []string{
			"notice: CronJob web has the same name as another workload; its service is named web-cronjob",
			"notice: CronJob web: its scheduler service is named web-scheduler-1 because web-scheduler is already used",
			"notice: CronJob web: service web-scheduler-1 mounts the Docker socket, which gives it root-equivalent access to the host",
		}, warningStrings(r.Warnings))
		assert.Equal(t, "nginx", r.Project.Services["web"].Image)
		assert.Equal(t, "nginx", r.Project.Services["web-scheduler"].Image)
		assert.Equal(t, []string{"cronjob-web-cronjob"}, r.Project.Services["web-cronjob"].Profiles)
		assert.Equal(t, "web-cronjob", schedulerEnv(t, r, "web-scheduler-1")["MAIN_SERVICES"])
	})

	t.Run("matching Service", func(t *testing.T) {
		service := serviceManifest("nightly", "type: NodePort\nselector: {app: nightly}\nports: [{port: 80, nodePort: 30080}]")
		r := convertManifest(t, joinDocs(service, cronJobManifest("nightly", "schedule: '@daily'", "", simpleTask)))
		assert.Contains(t, warningStrings(r.Warnings), "skip: skipped 1 Service resource(s) whose selector matches no workload: nightly")
		for name, svc := range r.Project.Services {
			assert.Empty(t, svc.Ports, name)
			assert.Empty(t, svc.Networks, name)
		}
	})

	t.Run("pre-install Job", func(t *testing.T) {
		migrate := withAnnotation(workloadManifest("batch/v1", "Job", "migrate", "", simpleTask), "helm.sh/hook", "pre-install")
		web := deployment("web", "initContainers:\n- {name: wait, image: busybox}\ncontainers:\n- {name: web, image: nginx}")
		r := convertManifest(t, joinDocs(migrate, web, cronJobManifest("nightly", "schedule: '@daily'", "", simpleTask)))
		assert.Contains(t, r.Project.Services["nightly-scheduler"].DependsOn, "migrate")
		assert.Empty(t, r.Project.Services["nightly"].DependsOn)
		for name, svc := range r.Project.Services {
			assert.NotContains(t, svc.DependsOn, "nightly", name)
			assert.NotContains(t, svc.DependsOn, "nightly-scheduler", name)
		}
	})

	t.Run("pod IP", func(t *testing.T) {
		r := convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'", "", `
containers:
- name: task
  image: busybox
  env:
  - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
  - {name: MODE, value: full}`))
		require.Len(t, r.Skipped(), 1)
		assert.Contains(t, r.Skipped()[0].Message, "skipped environment variable IP of service nightly")
		task := r.Project.Services["nightly"]
		assert.Equal(t, []string{"MODE"}, slices.Collect(maps.Keys(task.Environment)))
		assert.Empty(t, task.Networks)
		assert.Empty(t, r.Project.Networks)
	})
}

func TestCronJobUnaffectedResources(t *testing.T) {
	ingress := "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: web}\nspec: {rules: []}"
	web := deployment("web", "containers:\n- {name: web, image: nginx}")
	hook := withAnnotation(cronJobManifest("nightly", "schedule: '@daily'", "", simpleTask), "helm.sh/hook", "post-upgrade")
	r := convertManifest(t, joinDocs(ingress, web, hook))
	assert.Equal(t, []string{
		"skip: skipped 1 Ingress resource(s): web; use --ingress to serve them through a local reverse proxy",
		"skip: skipped 1 post-upgrade hook resource(s): nightly",
	}, warningStrings(r.Warnings))
	assert.Equal(t, []string{"CronJob/nightly", "Ingress/web"}, manifestNames(r))
	require.Equal(t, []string{"web"}, slices.Collect(maps.Keys(r.Project.Services)))
	assert.False(t, mountsSocket(r.Project.Services["web"]))

	with := convertManifest(t, joinDocs(web, cronJobManifest("nightly", "schedule: '@daily'", "", simpleTask)))
	assert.Equal(t, r.Project.Services["web"], with.Project.Services["web"])
}

func TestCronJobStatefulSetClaim(t *testing.T) {
	statefulSet := workloadManifest("apps/v1", "StatefulSet", "db", `
serviceName: db
replicas: 2
volumeClaimTemplates:
- metadata: {name: data}
  spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}`, `
containers:
- {name: db, image: postgres, volumeMounts: [{name: data, mountPath: /data}]}`)
	backup := func(claim string) string {
		return cronJobManifest("backup", "schedule: '@daily'", "", `
containers:
- {name: backup, image: busybox, volumeMounts: [{name: source, mountPath: /source}]}
volumes: [{name: source, persistentVolumeClaim: {claimName: `+claim+`}}]`)
	}
	for name, docs := range map[string][]string{
		"CronJob first":     {backup("data-db-0"), statefulSet},
		"StatefulSet first": {statefulSet, backup("data-db-0")},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, joinDocs(docs...))
			assert.Empty(t, r.Skipped())
			volume := volumeSources(r.Project.Services["db-0"])["/data"]
			require.NotEmpty(t, volume)
			assert.Equal(t, volume, volumeSources(r.Project.Services["backup"])["/source"])
			assert.Equal(t, volume, volumeSources(r.Project.Services["backup-scheduler"])["/teachart/volumes/"+volume])
			assert.Len(t, r.Project.Volumes, 2)
			assert.Equal(t, []string{"CronJob/backup"}, manifestNames(r))
		})
	}

	r := convertManifest(t, joinDocs(statefulSet, backup("data-db-1")))
	assert.Equal(t, volumeSources(r.Project.Services["db-1"])["/data"], volumeSources(r.Project.Services["backup"])["/source"])

	r = convertManifest(t, joinDocs(statefulSet, backup("data-db-2")))
	assert.Len(t, r.Project.Volumes, 3)
	assert.Equal(t, "data-db-2", volumeSources(r.Project.Services["backup"])["/source"])
}
