// Copyright © 2024 TeaChart Authors

package convert

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func podManifest(name, podSpec string) string {
	return "apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + name + "\n  labels: {app: " + name + "}\nspec:\n" + indent(podSpec, 2) + "\n"
}

func convertManifest(t *testing.T, manifest string) *Result {
	t.Helper()
	return convertWith(t, manifest, Options{ProjectName: "demo"})
}

func convertWithoutSymlinks(t *testing.T, manifest string) *Result {
	t.Helper()
	return convertWith(t, manifest, Options{ProjectName: "demo", NoSymlinks: true})
}

func convertWith(t *testing.T, manifest string, opts Options) *Result {
	t.Helper()
	result, err := Convert([]Input{{Name: "chart/templates/all.yaml", Content: manifest}}, opts)
	require.NoError(t, err)
	return result
}

func TestConvertRejectsInvalidImage(t *testing.T) {
	for _, image := range []string{"", ":1.27-alpine"} {
		_, err := Convert([]Input{{Name: "t.yaml", Content: deployment("web", "containers:\n- {name: web, image: '"+image+"'}")}}, Options{ProjectName: "demo"})
		require.Error(t, err, "image %q", image)
		assert.Contains(t, err.Error(), "service web")
	}
}

func TestConvertRestartPolicy(t *testing.T) {
	runConvertCases(t, []convertCase{
		{
			name: "long-running workloads restart always, pods follow their restartPolicy, jobs never restart, init services retry unless the pod never restarts",
			manifest: joinDocs(
				deployment("web", "containers:\n- {name: web, image: nginx}\ninitContainers:\n- {name: prep, image: busybox}"),
				podManifest("failing", "restartPolicy: OnFailure\ncontainers:\n- {name: c, image: nginx}"),
				podManifest("once", "restartPolicy: Never\ninitContainers:\n- {name: prep, image: busybox}\ncontainers:\n- {name: c, image: nginx}"),
				podManifest("plain", "containers:\n- {name: c, image: nginx}"),
				workloadManifest("batch/v1", "Job", "task", "", "restartPolicy: Never\ninitContainers:\n- {name: prep, image: busybox}\ncontainers:\n- {name: t, image: task}"),
				workloadManifest("batch/v1", "Job", "retried", "", "restartPolicy: OnFailure\ninitContainers:\n- {name: prep, image: busybox}\ncontainers:\n- {name: t, image: task}"),
			),
			want: `
services:
  web: {restart: always}
  web-init-prep: {restart: on-failure}
  failing: {restart: on-failure}
  once: {restart: "no"}
  once-init-prep: {restart: "no"}
  plain: {restart: always}
  task: {restart: "no"}
  task-init-prep: {restart: "no"}
  retried: {restart: "no"}
  retried-init-prep: {restart: on-failure}
`,
		},
	})
}

func TestConvertPublishedPortOfReplicatedService(t *testing.T) {
	manifest := joinDocs(
		workloadManifest("apps/v1", "Deployment", "web", "replicas: 3", "containers:\n- {name: web, image: nginx, ports: [{containerPort: 80}]}"),
		serviceManifest("web", "selector: {app: web}\ntype: NodePort\nports: [{port: 80, nodePort: 30080}]"),
	)
	result := convertManifest(t, manifest)
	assert.Equal(t, []string{"notice: service web uses random host ports for its replicas. Run docker compose port --index <n> web 80 to find the host port"}, warningStrings(result.Warnings))
	ports := result.Project.Services["web"].Ports
	require.Len(t, ports, 1)
	assert.Empty(t, ports[0].Published)
	assert.Equal(t, uint32(80), ports[0].Target)
}

func TestConvertExecProbeUsesKubernetesDefaults(t *testing.T) {
	runConvertCases(t, []convertCase{
		{
			name:     "zero probe fields get the Kubernetes defaults",
			manifest: deployment("web", "containers:\n- name: web\n  image: nginx\n  livenessProbe:\n    exec: {command: [check]}"),
			want: `
services:
  web:
    healthcheck: {test: [CMD, check], interval: 10s, timeout: 1s, retries: 3}
`,
		},
		{
			name:     "explicit probe fields and initial delay are kept",
			manifest: deployment("web", "containers:\n- name: web\n  image: nginx\n  livenessProbe:\n    exec: {command: [check]}\n    periodSeconds: 5\n    timeoutSeconds: 2\n    failureThreshold: 7\n    initialDelaySeconds: 30"),
			want: `
services:
  web:
    healthcheck: {test: [CMD, check], interval: 5s, timeout: 2s, retries: 7, start_period: 30s}
`,
		},
	})
}

func TestConvertSharedMemoryEmptyDirUsesNamedVolume(t *testing.T) {
	shared := deployment("web", `
containers:
- {name: a, image: nginx, volumeMounts: [{name: cache, mountPath: /a}]}
- {name: b, image: nginx, volumeMounts: [{name: cache, mountPath: /b}]}
volumes:
- name: cache
  emptyDir: {medium: Memory}
`)
	result := convertManifest(t, shared)
	assert.Contains(t, result.Project.Volumes, "web-cache")
	assert.Equal(t, 1, countWarnings(result, WarningNotice, "emptyDir cache of Deployment web uses a named volume instead of medium Memory because Compose services cannot share tmpfs"))
	for _, name := range []string{"web-a", "web-b"} {
		require.Len(t, result.Project.Services[name].Volumes, 1)
		assert.Equal(t, "volume", result.Project.Services[name].Volumes[0].Type)
		assert.Equal(t, "web-cache", result.Project.Services[name].Volumes[0].Source)
	}

	single := deployment("web", `
containers:
- {name: a, image: nginx, volumeMounts: [{name: cache, mountPath: /a}]}
volumes:
- name: cache
  emptyDir: {medium: Memory}
`)
	result = convertManifest(t, single)
	assert.Equal(t, "tmpfs", result.Project.Services["web"].Volumes[0].Type)
	assert.Empty(t, result.Project.Volumes)
}

func TestConvertMemoryEmptyDirMountedTwiceInOneContainer(t *testing.T) {
	for name, tc := range map[string]struct{ first, second, source string }{
		"whole":   {"", "", "web-cache"},
		"subPath": {", subPath: tmp", ", subPath: tmp/", "web-cache-tmp"},
	} {
		t.Run(name, func(t *testing.T) {
			pod := `containers:
- name: web
  image: nginx
  volumeMounts: [{name: cache, mountPath: /a` + tc.first + `}, {name: cache, mountPath: /b` + tc.second + `}]
volumes: [{name: cache, emptyDir: {medium: Memory}}]`
			mounts := convertManifest(t, deployment("web", pod)).Project.Services["web"].Volumes
			require.Len(t, mounts, 2)
			for _, mount := range mounts {
				assert.Equal(t, "volume", mount.Type)
				assert.Equal(t, tc.source, mount.Source)
			}
			scaled := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", pod))
			assert.Equal(t, "tmpfs", scaled.Project.Services["web"].Volumes[0].Type)
			require.Len(t, scaled.Warnings, 1)
			assert.Contains(t, scaled.Warnings[0].Message, "service web uses a private mount because Compose cannot share it")
		})
	}
}

func TestConvertClaimTemplateSubPath(t *testing.T) {
	const (
		skipped  = " in StatefulSet db: the whole volume is mounted instead"
		existing = ". The existing volume may keep its data at the root, see the README for how to move it to the subPath"
	)
	previous := map[string]string{"data": "default/StatefulSet/db/0/data", "data-db-1": "default/StatefulSet/db/1/data"}
	for name, tc := range map[string]struct{ mounts, warning string }{
		"none": {"[{name: data, mountPath: /data}]", ""},
		"one":  {"[{name: data, mountPath: /data, subPath: pg}]", "skipped subPath pg of volume claim template data" + skipped + existing},
		"same": {"[{name: data, mountPath: /data, subPath: pg}, {name: data, mountPath: /alias, subPath: pg/}]", "skipped subPath pg of volume claim template data" + skipped + existing},
		"different": {
			"[{name: data, mountPath: /conf, subPath: conf}, {name: data, mountPath: /data, subPath: pg}]",
			"skipped subPath conf, pg of volume claim template data" + skipped + ", so these paths share the same files" + existing,
		},
		"whole and subPath": {
			"[{name: data, mountPath: /all}, {name: data, mountPath: /data, subPath: pg}]",
			"skipped subPath pg of volume claim template data" + skipped + ", so this path shares the same files with the other mounts of the claim" + existing,
		},
		"absolute": {"[{name: data, mountPath: /data, subPath: /pg}]", "skipped subPath /pg of volume claim template data" + skipped + existing},
		"subPathExpr": {
			"[{name: data, mountPath: /data, subPathExpr: $(POD)}]", "skipped subPath $(POD) of volume claim template data" + skipped,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Convert([]Input{{Name: "all.yaml", Content: workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: db\nvolumeClaimTemplates: [{metadata: {name: data}}]",
				"containers: [{name: db, image: postgres, volumeMounts: "+tc.mounts+"}]")}}, Options{ProjectName: "demo", PreviousVolumeOwners: previous})
			require.NoError(t, err)
			assert.Equal(t, previous, r.VolumeOwners)
			assert.Empty(t, r.SubPathVolumes)
			for service, source := range map[string]string{"db-0": "data", "db-1": "data-db-1"} {
				for _, mount := range r.Project.Services[service].Volumes {
					assert.Equal(t, source, mount.Source)
					assert.Empty(t, mount.Volume.Subpath)
				}
			}
			if tc.warning == "" {
				assert.Empty(t, r.Warnings)
				return
			}
			assert.Equal(t, []Warning{{WarningSkip, tc.warning}}, r.Warnings)
		})
	}
}

func countWarnings(result *Result, kind WarningKind, message string) int {
	count := 0
	for _, w := range result.Warnings {
		if w.Kind == kind && w.Message == message {
			count++
		}
	}
	return count
}

func TestConvertMountedFileModes(t *testing.T) {
	manifest := joinDocs(
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg}\ndata: {a.conf: A, b.conf: B, c.conf: C}\n",
		"apiVersion: v1\nkind: Secret\nmetadata: {name: sec}\nstringData: {xkey: xv, ykey: yv}\n",
		deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: cfg, mountPath: /etc/cfg}
  - {name: plain, mountPath: /etc/plain}
  - {name: sec, mountPath: /etc/sec}
  - {name: defsec, mountPath: /etc/defsec}
volumes:
- name: cfg
  configMap:
    name: cfg
    defaultMode: 0400
    items:
    - {key: a.conf, path: a.conf, mode: 0755}
    - {key: b.conf, path: b.conf}
- name: plain
  configMap:
    name: cfg
    items: [{key: c.conf, path: c.conf}]
- name: sec
  secret:
    secretName: sec
    items:
    - {key: xkey, path: xkey, mode: 0440}
- name: defsec
  secret:
    secretName: sec
    items: [{key: ykey, path: ykey}]
`),
	)
	result := convertWithoutSymlinks(t, manifest)
	modes := map[string]os.FileMode{}
	for _, file := range result.Files {
		modes[file.Path] = file.Mode
	}
	assert.Equal(t, os.FileMode(0o755), modes["files/configmap-cfg-0755/a.conf"])
	assert.Equal(t, os.FileMode(0o400), modes["files/configmap-cfg-0400/b.conf"])
	assert.Equal(t, os.FileMode(0o644), modes["files/configmap-cfg/c.conf"])
	assert.Equal(t, os.FileMode(0o440), modes["files/secret-sec-0440/xkey"])
	assert.Equal(t, os.FileMode(0o600), modes["files/secret-sec/ykey"])
}

func TestCheckManifests(t *testing.T) {
	list := "apiVersion: v1\nkind: List\nitems:\n- {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n"
	assert.NoError(t, CheckManifests([]Input{{Name: "list.yaml", Content: list}}))
	assert.ErrorIs(t, CheckManifests([]Input{{Name: "empty.yaml", Content: "# only a comment\n"}}), ErrNoDocuments)

	var notManifests *NotManifestsError
	err := CheckManifests([]Input{{Name: "values.yaml", Content: "replicas: 2\n"}})
	require.ErrorAs(t, err, &notManifests)
	assert.Equal(t, "values.yaml", notManifests.Source)
}

func TestContainsManifest(t *testing.T) {
	manifest := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n"
	assert.True(t, ContainsManifest(Input{Name: "a.yaml", Content: manifest}))
	assert.True(t, ContainsManifest(Input{Name: "mixed.yaml", Content: "replicas: 2\n---\n" + manifest}))
	assert.False(t, ContainsManifest(Input{Name: "values.yaml", Content: "replicas: 2\n---\nname: x\n"}))
	assert.False(t, ContainsManifest(Input{Name: "kind-only.yaml", Content: "kind: Pod\n"}))
	assert.False(t, ContainsManifest(Input{Name: "empty.yaml", Content: "# nothing\n"}))
}

func TestConvertSameKeyWithDifferentModesGetsOwnFiles(t *testing.T) {
	manifest := joinDocs(
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg}\ndata: {run.sh: echo}\n",
		"apiVersion: v1\nkind: Secret\nmetadata: {name: sec}\nstringData: {key: v}\n",
		deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: plain, mountPath: /etc/plain}
  - {name: exec, mountPath: /etc/exec}
  - {name: secplain, mountPath: /etc/secplain}
  - {name: secopen, mountPath: /etc/secopen}
volumes:
- name: plain
  configMap: {name: cfg}
- name: exec
  configMap:
    name: cfg
    items: [{key: run.sh, path: run.sh, mode: 0755}]
- name: secplain
  secret: {secretName: sec}
- name: secopen
  secret:
    secretName: sec
    items: [{key: key, path: key, mode: 0444}]
`),
	)
	result := convertWithoutSymlinks(t, manifest)
	modes := map[string]os.FileMode{}
	for _, file := range result.Files {
		modes[file.Path] = file.Mode
	}
	assert.Equal(t, os.FileMode(0o644), modes["files/configmap-cfg/run.sh"])
	assert.Equal(t, os.FileMode(0o755), modes["files/configmap-cfg-0755/run.sh"])
	assert.Equal(t, os.FileMode(0o600), modes["files/secret-sec/key"])
	assert.Equal(t, os.FileMode(0o444), modes["files/secret-sec-0444/key"])
}
