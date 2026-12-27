// Copyright © 2026 TeaChart Authors

package convert

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/xkube"
)

func hookJob(name, hooks, weight, podSpec string) string {
	annotations := fmt.Sprintf("%s\n    %s: %q", hooks, hookWeightAnnotation, weight)
	return withAnnotation(workloadManifest("batch/v1", "Job", name, "", podSpec), hookAnnotation, annotations)
}

func hookDoc(kind, name, hooks, body string) string {
	manifest := fmt.Sprintf("apiVersion: v1\nkind: %s\nmetadata:\n  name: %s\n%s\n", kind, name, body)
	if hooks == "" {
		return manifest
	}
	return withAnnotation(manifest, hookAnnotation, hooks)
}

func workloadExtension(t *testing.T, r *Result, service string) xkube.Workload {
	t.Helper()
	require.Contains(t, r.Project.Services, service)
	ext, err := xkube.DecodeService(service, r.Project.Services[service].Extensions)
	require.NoError(t, err)
	return ext
}

func hookManifests(t *testing.T, r *Result) []string {
	t.Helper()
	project, err := xkube.DecodeProject(r.Project.Extensions)
	require.NoError(t, err)
	names := []string{}
	for _, m := range project.Manifests {
		meta := m["metadata"].(map[string]any)
		name := fmt.Sprintf("%s/%s", m["kind"], meta["name"])
		if annotations, _ := meta["annotations"].(map[string]any); annotations[hookAnnotation] != nil {
			name += fmt.Sprintf(" (%s)", annotations[hookAnnotation])
		}
		names = append(names, name)
	}
	return names
}

func fileContent(t *testing.T, r *Result, path string) string {
	t.Helper()
	i := slices.IndexFunc(r.Files, func(f File) bool { return f.Path == path })
	require.GreaterOrEqual(t, i, 0, "no file %s", path)
	return string(r.Files[i].Content)
}

func TestConvertUpgradeHooks(t *testing.T) {
	const probe = "livenessProbe: {httpGet: {port: 80}}"
	const full = `restartPolicy: Never
securityContext: {runAsUser: 1000}
initContainers:
- {name: wait, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
- {name: proxy, image: busybox, restartPolicy: Always, startupProbe: {exec: {command: ["true"]}}}
containers:
- {name: schema, image: busybox, ` + probe + `, volumeMounts: [{name: work, mountPath: /work}]}
- {name: data, image: busybox}
volumes: [{name: work, emptyDir: {}}]`
	web := deployment("web", "initContainers: [{name: init, image: busybox}]\ncontainers: [{name: web, image: nginx, "+probe+"}]")
	r := convertManifest(t, joinDocs(
		web,
		"apiVersion: v1\nkind: Service\nmetadata: {name: upgrade}\nspec: {selector: {app: upgrade}, ports: [{port: 80}]}",
		hookJob("setup", "pre-install,pre-upgrade", "-5", simpleTask),
		hookJob("seed", "post-install", "", simpleTask),
		hookJob("upgrade", "pre-upgrade", "3", full),
		hookJob("web", "post-upgrade", "invalid", simpleTask),
	))

	upgrade := []string{"upgrade-init-wait", "upgrade-init-proxy", "upgrade-schema", "upgrade-data", "upgrade-schema-volume-permissions"}
	for _, name := range append(slices.Clone(upgrade), "web-job") {
		svc := r.Project.Services[name]
		require.Equal(t, []string{UpgradeProfile}, svc.Profiles, name)
		require.Empty(t, svc.Networks, name)
		require.Empty(t, svc.Ports, name)
		require.True(t, workloadExtension(t, r, name).ComposeOnly, name)
		for dependency := range svc.DependsOn {
			require.Contains(t, upgrade, dependency, name)
		}
	}
	for _, name := range upgrade {
		require.Equal(t, &xkube.Hook{Job: "default/upgrade", Types: []string{"pre-upgrade"}, Weight: 3}, workloadExtension(t, r, name).Hook, name)
	}
	require.Equal(t, restartNever, r.Project.Services["upgrade-init-wait"].Restart)
	require.Equal(t, restartAlways, r.Project.Services["upgrade-init-proxy"].Restart)
	require.Equal(t, types.ServiceConditionHealthy, r.Project.Services["upgrade-schema"].DependsOn["upgrade-init-proxy"].Condition)
	require.Equal(t, &xkube.Hook{Job: "default/web", Types: []string{"post-upgrade"}}, workloadExtension(t, r, "web-job").Hook)

	for _, name := range []string{"web", "web-init-init", "seed", "setup", "teachart-probe"} {
		svc := r.Project.Services[name]
		require.Empty(t, svc.Profiles, name)
		for dependency := range svc.DependsOn {
			require.NotContains(t, append(slices.Clone(upgrade), "web-job"), dependency, name)
		}
	}
	require.Equal(t, conditionCompleted, r.Project.Services["web"].DependsOn["setup"].Condition)
	require.Equal(t, conditionCompleted, r.Project.Services["seed"].DependsOn["setup"].Condition)
	setup := workloadExtension(t, r, "setup")
	require.False(t, setup.ComposeOnly)
	require.Equal(t, &xkube.Hook{Job: "default/setup", Types: []string{"pre-install", "pre-upgrade"}, Weight: -5}, setup.Hook)
	require.Nil(t, workloadExtension(t, r, "web").Hook)
	require.Nil(t, workloadExtension(t, r, "teachart-probe").Hook)

	require.Equal(t, []UpgradeJob{
		{Job: "default/setup", Types: []string{"pre-install", "pre-upgrade"}, Weight: -5, Services: []string{"setup"}, Install: true},
		{Job: "default/web", Types: []string{"post-upgrade"}, Services: []string{"web-job"}},
		{Job: "default/upgrade", Types: []string{"pre-upgrade"}, Weight: 3, Services: []string{"upgrade-schema", "upgrade-data"}},
	}, r.UpgradeJobs)
	require.ElementsMatch(t, []string{"Job/upgrade (pre-upgrade)", "Job/web (post-upgrade)", "Service/upgrade"}, hookManifests(t, r))

	t.Run("same name", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			hookJob("migrate", "pre-upgrade", "", simpleTask),
			hookJob("migrate", "post-upgrade", "", simpleTask),
			hookJob("migrate", "pre-install", "", simpleTask),
			deployment("migrate-job", "containers: [{name: web, image: nginx}]"),
		))
		require.Equal(t, []string{"pre-install"}, workloadExtension(t, r, "migrate").Hook.Types)
		require.Nil(t, workloadExtension(t, r, "migrate-job").Hook)
		require.Equal(t, []string{"pre-upgrade"}, workloadExtension(t, r, "migrate-job-1").Hook.Types)
		require.Equal(t, []string{"post-upgrade"}, workloadExtension(t, r, "migrate-job-2").Hook.Types)
	})
}

const hookResourceTask = `restartPolicy: Never
containers:
- name: task
  image: busybox
  envFrom: [{configMapRef: {name: settings}}, {secretRef: {name: login}}]
  env:
  - {name: ONE, valueFrom: {configMapKeyRef: {name: settings, key: mode}}}
  - {name: TWO, valueFrom: {secretKeyRef: {name: login, key: password}}}
  volumeMounts:
  - {name: settings, mountPath: /settings}
  - {name: login, mountPath: /login}
  - {name: data, mountPath: /data}
volumes:
- {name: settings, configMap: {name: settings}}
- {name: login, secret: {secretName: login}}
- {name: data, persistentVolumeClaim: {claimName: data}}`

func TestHookResources(t *testing.T) {
	settings := func(hooks, mode string) string {
		return hookDoc("ConfigMap", "settings", hooks, "data: {mode: "+mode+"}")
	}
	login := func(hooks, password string) string {
		return hookDoc("Secret", "login", hooks, "stringData: {password: "+password+"}")
	}
	const claim = "spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}"
	mode := func(t *testing.T, r *Result, service string) string {
		t.Helper()
		value := r.Project.Services[service].Environment["ONE"]
		require.NotNil(t, value)
		return *value
	}

	for _, hooks := range []string{"pre-install", "post-upgrade"} {
		t.Run("used by "+hooks, func(t *testing.T) {
			r := convertWithoutSymlinks(t, joinDocs(
				settings("pre-install,pre-upgrade", "hooked"), login("pre-install,pre-upgrade", "fake"),
				hookDoc("PersistentVolumeClaim", "data", "pre-install,pre-upgrade", claim),
				hookJob("task", hooks, "", hookResourceTask),
			))
			require.Empty(t, r.Skipped())
			svc := r.Project.Services["task"]
			for name, want := range map[string]string{"mode": "hooked", "ONE": "hooked", "password": "fake", "TWO": "fake"} {
				require.NotNil(t, svc.Environment[name], name)
				require.Equal(t, want, *svc.Environment[name], name)
			}
			require.Equal(t, []string{"TWO", "password"}, r.SecretEnv["task"])
			require.Equal(t, "hooked", fileContent(t, r, "files/configmap-settings__pre-install-pre-upgrade/mode"))
			require.Equal(t, "fake", fileContent(t, r, "files/secret-login__pre-install-pre-upgrade/password"))
			require.Len(t, svc.Configs, 1)
			require.Len(t, svc.Secrets, 1)
			require.Len(t, svc.Volumes, 1)
			require.Equal(t, "data", svc.Volumes[0].Source)
			require.Subset(t, hookManifests(t, r), []string{"ConfigMap/settings (pre-install,pre-upgrade)", "Secret/login (pre-install,pre-upgrade)", "PersistentVolumeClaim/data (pre-install,pre-upgrade)"})
		})
	}

	t.Run("only hook Jobs", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			settings("pre-upgrade", "hooked"), login("pre-upgrade", "fake"),
			strings.Replace(deployment("web", hookResourceTask), "restartPolicy: Never", "restartPolicy: Always", 1),
		))
		require.Empty(t, r.Project.Services["web"].Environment)
		skipped := warningStrings(r.Skipped())
		require.Contains(t, skipped, "skip: skipped 2 pre-upgrade hook resource(s): login, settings")
		require.Contains(t, skipped, "skip: skipped environment of service web: ConfigMap settings is not part of the rendered manifests")
		require.Contains(t, skipped, "skip: skipped Secret volume login of service web: not part of the rendered manifests")
	})

	const reference = "restartPolicy: Never\ncontainers:\n- {name: task, image: busybox, env: [{name: ONE, valueFrom: {configMapKeyRef: {name: settings, key: mode}}}]}"
	t.Run("precedence", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			settings("", "ordinary"), settings("pre-install", "install"), settings("pre-upgrade", "upgrade"),
			hookJob("before-install", "pre-install", "", reference),
			hookJob("before-upgrade", "pre-upgrade", "", reference),
			hookJob("after-upgrade", "post-upgrade", "", reference),
			deployment("web", strings.TrimPrefix(reference, "restartPolicy: Never\n")),
		))
		require.Empty(t, r.Warnings)
		require.Equal(t, "install", mode(t, r, "before-install"))
		require.Equal(t, "upgrade", mode(t, r, "before-upgrade"))
		require.Equal(t, "ordinary", mode(t, r, "after-upgrade"))
		require.Equal(t, "ordinary", mode(t, r, "web"))
		require.ElementsMatch(t, []string{
			"ConfigMap/settings", "ConfigMap/settings (pre-install)", "ConfigMap/settings (pre-upgrade)", "Job/before-upgrade (pre-upgrade)", "Job/after-upgrade (post-upgrade)",
		}, hookManifests(t, r))
	})

	t.Run("same operation", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			settings("pre-upgrade", "upgrade"), settings("pre-install", "install"),
			hookJob("after-install", "post-install", "", reference), hookJob("after-upgrade", "post-upgrade", "", reference),
		))
		require.Empty(t, r.Warnings)
		require.Equal(t, "install", mode(t, r, "after-install"))
		require.Equal(t, "upgrade", mode(t, r, "after-upgrade"))
	})

	both := hookJob("task", "pre-install,pre-upgrade", "", reference)
	t.Run("any other hook", func(t *testing.T) {
		r := convertManifest(t, joinDocs(settings("pre-install", "install"), hookJob("task", "post-upgrade", "", reference)))
		require.Empty(t, r.Warnings)
		require.Equal(t, "install", mode(t, r, "task"))
	})

	t.Run("claim shared with an ordinary workload", func(t *testing.T) {
		const mount = "containers: [{name: main, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}]\nvolumes: [{name: data, persistentVolumeClaim: {claimName: data}}]"
		manifest := joinDocs(
			hookDoc("PersistentVolumeClaim", "data", "pre-install", claim),
			hookJob("setup", "pre-install", "", "restartPolicy: Never\n"+mount),
			hookJob("both", "pre-install,pre-upgrade", "", "restartPolicy: Never\n"+mount),
			hookJob("before", "pre-upgrade", "", "restartPolicy: Never\n"+mount),
			hookJob("after", "post-upgrade", "", "restartPolicy: Never\n"+mount),
			deployment("web", mount),
		)
		first := convertRelease(t, nil, manifest)
		for _, r := range []*Result{first, convertRelease(t, first.VolumeOwners, manifest)} {
			require.Empty(t, r.Warnings)
			require.Equal(t, []string{"data"}, sortedKeys(r.Project.Volumes))
			for _, name := range []string{"setup", "both", "before", "after", "web"} {
				volumes := r.Project.Services[name].Volumes
				require.Len(t, volumes, 1, name)
				require.Equal(t, "data", volumes[0].Source, name)
			}
		}
	})

	t.Run("same content", func(t *testing.T) {
		r := convertManifest(t, joinDocs(settings("pre-install", "same"), settings("pre-upgrade", "same"), both))
		require.Empty(t, r.Warnings)
	})
	t.Run("different content", func(t *testing.T) {
		r := convertManifest(t, joinDocs(settings("pre-install", "install"), settings("pre-upgrade", "upgrade"), both))
		require.Equal(t, "upgrade", mode(t, r, "task"))
		require.Contains(t, warningStrings(r.Skipped()),
			"skip: skipped ConfigMap settings with hook pre-install for Job task: its content differs from the one with hook pre-upgrade, which is used")
	})

	t.Run("ordinary references of upgrade Jobs", func(t *testing.T) {
		r := convertManifest(t, joinDocs(
			settings("", "ordinary"), login("", "fake"), hookDoc("PersistentVolumeClaim", "data", "", claim),
			hookJob("task", "pre-upgrade", "", hookResourceTask),
		))
		require.Empty(t, r.Warnings)
		require.Equal(t, "ordinary", mode(t, r, "task"))
		require.ElementsMatch(t, []string{"ConfigMap/settings", "Secret/login", "PersistentVolumeClaim/data", "Job/task (pre-upgrade)"}, hookManifests(t, r))
	})
}

func TestOtherHooksAreSkipped(t *testing.T) {
	account := func(kind, apiVersion string) string {
		return withAnnotation("apiVersion: "+apiVersion+"\nkind: "+kind+"\nmetadata:\n  name: runner\n", hookAnnotation, "pre-upgrade")
	}
	r := convertManifest(t, joinDocs(
		deployment("web", "containers: [{name: web, image: nginx}]"),
		hookJob("removed", "pre-delete", "", simpleTask),
		hookJob("cleaned", "post-delete", "", simpleTask),
		hookJob("reverted", "pre-rollback", "", simpleTask),
		hookJob("restored", "post-rollback", "", simpleTask),
		hookJob("checked", "test", "", simpleTask),
		hookJob("mixed", "pre-rollback,post-upgrade", "", simpleTask),
		account("ServiceAccount", "v1"), account("Role", "rbac.authorization.k8s.io/v1"),
		hookDoc("ConfigMap", "unused", "pre-upgrade", "data: {}"),
	))
	require.Equal(t, []string{"mixed", "web"}, sortedKeys(r.Project.Services))
	require.Equal(t, []string{"post-upgrade"}, workloadExtension(t, r, "mixed").Hook.Types)
	require.Equal(t, []string{
		"notice: Job mixed runs only for its post-upgrade hook, not for pre-rollback",
		"skip: skipped 1 post-delete hook resource(s): cleaned",
		"skip: skipped 1 post-rollback hook resource(s): restored",
		"skip: skipped 1 pre-delete hook resource(s): removed",
		"skip: skipped 1 pre-rollback hook resource(s): reverted",
		"skip: skipped 3 pre-upgrade hook resource(s): runner, runner, unused",
		"skip: skipped 1 test hook resource(s): checked",
	}, warningStrings(r.Warnings))
	require.ElementsMatch(t, []string{
		"Job/removed (pre-delete)", "Job/cleaned (post-delete)", "Job/reverted (pre-rollback)", "Job/restored (post-rollback)", "Job/checked (test)",
		"Job/mixed (pre-rollback,post-upgrade)", "ServiceAccount/runner (pre-upgrade)", "Role/runner (pre-upgrade)", "ConfigMap/unused (pre-upgrade)",
	}, hookManifests(t, r))
}

func TestInstallHookServices(t *testing.T) {
	const migrate = `restartPolicy: Never
serviceAccountName: migrate
securityContext: {runAsUser: 1000}
initContainers:
- {name: wait, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
- {name: proxy, image: busybox, restartPolicy: Always}
containers:
- {name: schema, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
- {name: data, image: busybox, env: [{name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}]}
volumes: [{name: work, emptyDir: {}}]`
	docs := []string{
		deployment("web", "initContainers: [{name: init, image: busybox}]\ncontainers: [{name: web, image: nginx}]"),
		hookJob("migrate", "pre-install,pre-upgrade", "-5", migrate),
		hookJob("seed", "post-install", "", simpleTask),
		hookJob("upgrade", "pre-upgrade", "", simpleTask),
	}
	// services leaves out what tells the conversion back to Helm to restore the Jobs.
	services := func(r *Result) types.Services {
		for _, svc := range r.Project.Services {
			ext := svc.Extensions[kubeKey].(map[string]any)
			delete(ext, "composeOnly")
			delete(ext, "serviceAccountName")
		}
		return r.Project.Services
	}
	jobs := []string{"migrate-init-wait", "migrate-init-proxy", "migrate-schema", "migrate-data", "migrate-schema-volume-permissions", "seed"}
	for _, order := range []string{"in order", "reversed"} {
		t.Run(order, func(t *testing.T) {
			manifest := joinDocs(docs...)
			r := convertManifest(t, manifest)
			for _, name := range jobs {
				require.True(t, workloadExtension(t, r, name).ComposeOnly, name)
				require.NotNil(t, workloadExtension(t, r, name).Hook, name)
				require.Empty(t, r.Project.Services[name].Profiles, name)
			}
			require.Equal(t, "migrate", workloadExtension(t, r, "migrate-schema").ServiceAccountName)
			require.False(t, workloadExtension(t, r, "web").ComposeOnly)
			require.Equal(t, conditionCompleted, r.Project.Services["web"].DependsOn["migrate-schema"].Condition)
			require.Equal(t, []string{UpgradeProfile}, r.Project.Services["upgrade"].Profiles)
			require.ElementsMatch(t, []string{"Job/migrate (pre-install,pre-upgrade)", "Job/seed (post-install)", "Job/upgrade (pre-upgrade)"}, hookManifests(t, r))

			plain := convertManifest(t, strings.Replace(manifest, "serviceAccountName: migrate", "serviceAccountName: default", 1))
			require.Equal(t, []string{"Job/upgrade (pre-upgrade)"}, hookManifests(t, plain))
			require.False(t, workloadExtension(t, plain, "seed").ComposeOnly)
			require.Equal(t, plain.UpgradeJobs, r.UpgradeJobs)
			require.Equal(t, services(plain), services(r))
		})
		slices.Reverse(docs)
	}
}
