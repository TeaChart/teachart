package convert

import (
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkGrafanaPermissions(t *testing.T, project *types.Project, name string) {
	t.Helper()
	app := project.Services[name]
	permissions := name + "-volume-permissions"
	require.Contains(t, project.Services, permissions)
	helper := project.Services[permissions]
	assert.Equal(t, volumePermissionsImage, helper.Image)
	assert.Equal(t, "root", helper.User)
	assert.Equal(t, "no", helper.Restart)
	assert.Equal(t, types.ShellCommand{"chmod", "0777", "/teachart-volumes/0", "/teachart-volumes/1", "/teachart-volumes/2"}, helper.Command)
	assert.Equal(t, map[string]any{"composeOnly": true}, helper.Extensions[kubeKey])
	assert.Equal(t, "service_completed_successfully", app.DependsOn[permissions].Condition)
	assert.True(t, app.DependsOn[permissions].Required)
	require.Len(t, helper.Volumes, 3)
	paths := map[string]string{}
	for _, mount := range app.Volumes {
		assert.True(t, mount.Volume.NoCopy, mount.Target)
		paths[mount.Target] = mount.Source
	}
	var sources []string
	for i, mount := range helper.Volumes {
		require.NotEmpty(t, mount.Source)
		sources = append(sources, mount.Source)
		assert.Equal(t, helper.Command[i+2], mount.Target)
		assert.Equal(t, map[string]any{"emptyDir": true}, project.Volumes[mount.Source].Extensions[kubeKey])
		assert.False(t, mount.ReadOnly)
		assert.True(t, mount.Volume.NoCopy)
	}
	assert.ElementsMatch(t, []string{paths["/tmp"], paths["/var/lib/grafana"], paths["/var/lib/grafana-search"]}, sources)
}

func TestConvertGrafanaVolumePermissions(t *testing.T) {
	r := convertManifest(t, deployment("grafana", `securityContext: {runAsUser: 472, runAsGroup: 472, fsGroup: 472}
containers:
- name: grafana
  image: grafana/grafana:13.4.0-distroless
  volumeMounts:
  - {name: search, mountPath: /var/lib/grafana-search}
  - {name: tmp, mountPath: /tmp}
  - {name: storage, mountPath: /var/lib/grafana}
volumes:
- {name: tmp, emptyDir: {}}
- {name: storage, emptyDir: {}}
- {name: search, emptyDir: {}}`))
	require.Empty(t, r.Warnings)
	assert.NotContains(t, r.ServiceIdentities, "grafana-volume-permissions")
	assert.Equal(t, "default/Deployment/grafana/emptyDir/search", r.VolumeOwners["grafana-search"])
	project := reloadCompose(t, r)
	assert.Equal(t, "472:472", project.Services["grafana"].User)
	checkGrafanaPermissions(t, project, "grafana")
}

func TestConvertScaledDeploymentEmptyDir(t *testing.T) {
	r := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", `securityContext: {runAsUser: 1000}
containers:
- name: web
  image: nginx
  volumeMounts: [{name: cache, mountPath: /cache}]
volumes: [{name: cache, emptyDir: {}}]`))
	p := reloadCompose(t, r)
	require.Len(t, p.Services, 1)
	assert.Empty(t, p.Volumes)
	web := p.Services["web"]
	assert.Equal(t, 2, *web.Deploy.Replicas)
	require.Len(t, web.Volumes, 1)
	assert.Equal(t, types.VolumeTypeVolume, web.Volumes[0].Type)
	assert.Empty(t, web.Volumes[0].Source)
	assert.Equal(t, 1, countWarnings(r, WarningNotice, "emptyDir cache of replicated Deployment web: Compose does not adjust non-root write permissions on per-replica anonymous volumes"))
}

func TestConvertScaledDeploymentSharedEmptyDir(t *testing.T) {
	r := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", `containers:
- name: app
  image: nginx
  volumeMounts: [{name: cache, mountPath: /cache}]
- name: sidecar
  image: busybox
  volumeMounts: [{name: cache, mountPath: /cache}]
volumes: [{name: cache, emptyDir: {}}]`))
	p := reloadCompose(t, r)
	require.Len(t, p.Services, 2)
	assert.Empty(t, p.Volumes)
	for name, svc := range p.Services {
		assert.Empty(t, svc.Volumes[0].Source)
		assert.Equal(t, 1, countWarnings(r, WarningNotice, "emptyDir cache of replicated Deployment web: service "+name+" uses a private mount because Compose cannot share it only within each replica"))
	}
}

func TestConvertNonRootMemoryEmptyDir(t *testing.T) {
	r := convertManifest(t, deployment("web", `securityContext: {runAsNonRoot: true}
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: cache, mountPath: /cache}
  - {name: ro, mountPath: /readonly, readOnly: true}
volumes: [{name: cache, emptyDir: {medium: Memory, sizeLimit: 32Mi}}, {name: ro, emptyDir: {medium: Memory, sizeLimit: 32Mi}}]`))
	assert.Empty(t, r.Warnings)
	p := reloadCompose(t, r)
	require.Len(t, p.Services, 1)
	assert.Empty(t, p.Volumes)
	mounts := p.Services["web"].Volumes
	require.Len(t, mounts, 2)
	for _, v := range mounts {
		assert.Equal(t, types.VolumeTypeTmpfs, v.Type)
		assert.Equal(t, v.Target == "/readonly", v.ReadOnly, v.Target)
		require.NotNil(t, v.Tmpfs)
		assert.Equal(t, uint32(0o1777), v.Tmpfs.Mode)
		assert.Equal(t, types.UnitBytes(32<<20), v.Tmpfs.Size)
	}
}

func TestConvertVolumePermissionsAcrossContainers(t *testing.T) {
	r := convertManifest(t, deployment("web", `initContainers:
- name: prep
  image: busybox
  securityContext: {runAsUser: 1001}
  volumeMounts: [{name: cache, mountPath: /cache}]
containers:
- name: app
  image: nginx
  volumeMounts: [{name: cache, mountPath: /bin, readOnly: true}]
- name: sidecar
  image: busybox
  volumeMounts: [{name: logs, mountPath: /cache}]
- name: proxy
  image: nginx
volumes:
- {name: cache, emptyDir: {}}
- {name: logs, emptyDir: {}}`))
	project := reloadCompose(t, r)
	require.Len(t, project.Services, 5)
	const helperName = "web-app-volume-permissions"
	helper := project.Services[helperName]
	require.Len(t, helper.Volumes, 2)
	assert.ElementsMatch(t, []string{"web-cache", "web-logs"}, []string{helper.Volumes[0].Source, helper.Volumes[1].Source})
	assert.Equal(t, types.ShellCommand{"chmod", "0777", "/teachart-volumes/0", "/teachart-volumes/1"}, helper.Command)
	assert.Equal(t, "/teachart-volumes/0", helper.Volumes[0].Target)
	assert.Equal(t, "/teachart-volumes/1", helper.Volumes[1].Target)
	assert.Equal(t, "/bin", project.Services["web-app"].Volumes[0].Target)
	assert.True(t, project.Services["web-app"].Volumes[0].ReadOnly)
	assert.Equal(t, conditionCompleted, project.Services["web-app"].DependsOn["web-init-prep"].Condition)
	for _, name := range []string{"web-init-prep", "web-app", "web-sidecar", "web-proxy"} {
		assert.Equal(t, conditionCompleted, project.Services[name].DependsOn[helperName].Condition, name)
	}
}

func TestConvertVolumePermissionsPerReplica(t *testing.T) {
	set := workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: peers", `securityContext: {runAsNonRoot: true}
containers:
- name: app
  image: busybox
  volumeMounts: [{name: work, mountPath: /work}]
volumes: [{name: work, emptyDir: {}}]`)
	other := deployment("db-0-volume-permissions", "containers: [{name: web, image: nginx}]")
	project := reloadCompose(t, convertManifest(t, joinDocs(set, other)))
	require.Len(t, project.Services, 5)
	assert.Equal(t, "nginx", project.Services["db-0-volume-permissions"].Image)
	for name, helper := range map[string]string{"db-0": "db-0-volume-permissions-1", "db-1": "db-1-volume-permissions"} {
		assert.Equal(t, conditionCompleted, project.Services[name].DependsOn[helper].Condition)
		require.Len(t, project.Services[helper].Volumes, 1)
		assert.Equal(t, name+"-work", project.Services[helper].Volumes[0].Source)
	}
}

func TestConvertVolumePermissionTriggers(t *testing.T) {
	for _, tc := range []struct {
		name, pod, container string
		helper               bool
	}{
		{"unset", "{}", "{}", false},
		{"root", "{runAsUser: 0}", "{}", false},
		{"root override", "{runAsUser: 472}", "{runAsUser: 0}", false},
		{"pod UID", "{runAsUser: 472}", "{}", true},
		{"container UID", "{runAsUser: 0}", "{runAsUser: 472}", true},
		{"fsGroup", "{fsGroup: 472}", "{}", false},
		{"root with group", "{fsGroup: 472, runAsUser: 472}", "{runAsUser: 0}", false},
		{"pod non-root", "{runAsNonRoot: true}", "{}", true},
		{"container non-root", "{}", "{runAsNonRoot: true}", true},
		{"non-root override", "{runAsNonRoot: true}", "{runAsNonRoot: false}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := convertManifest(t, deployment("app", `securityContext: `+tc.pod+`
containers:
- name: app
  image: busybox
  securityContext: `+tc.container+`
  volumeMounts: [{name: work, mountPath: /work}]
volumes: [{name: work, emptyDir: {}}]`))
			_, present := r.Project.Services["app-volume-permissions"]
			assert.Equal(t, tc.helper, present)
			assert.Equal(t, tc.helper, r.Project.Services["app"].Volumes[0].Source != "")
		})
	}
	r := convertManifest(t, deployment("app", `securityContext: {fsGroup: 472}
containers: [{name: app, image: busybox}]
volumes: [{name: unused, emptyDir: {}}]`))
	assert.Len(t, r.Project.Services, 1)
}

func fsGroupPod(security, container string) string {
	return deployment("app", `securityContext: `+security+`
initContainers:
- name: prep
  image: busybox
  volumeMounts: [{name: data, mountPath: /data}]
containers:
- name: app
  image: busybox
  securityContext: `+container+`
  volumeMounts:
  - {name: data, mountPath: /data}
  - {name: host, mountPath: /host}
volumes:
- {name: data, persistentVolumeClaim: {claimName: data}}
- {name: host, hostPath: {path: /srv}}`)
}

func TestConvertFSGroupClaim(t *testing.T) {
	p := reloadCompose(t, convertManifest(t, fsGroupPod("{fsGroup: 1000}", "{runAsUser: 1000}")))
	helper := p.Services["app-volume-permissions"]
	assert.Equal(t, types.ShellCommand{"sh", "-c", "chgrp 1000 /teachart-volumes/0 && chmod g+rwxs /teachart-volumes/0"}, helper.Command)
	require.Len(t, helper.Volumes, 1)
	assert.Equal(t, "data", helper.Volumes[0].Source)
	assert.Empty(t, helper.GroupAdd)
	for _, name := range []string{"app", "app-init-prep"} {
		svc := p.Services[name]
		assert.Equal(t, []string{"1000"}, svc.GroupAdd, name)
		assert.Equal(t, conditionCompleted, svc.DependsOn["app-volume-permissions"].Condition, name)
		assert.True(t, svc.Volumes[0].Volume.NoCopy, name)
		assert.Equal(t, map[string]any{"fsGroup": 1000}, svc.Extensions[kubeKey].(map[string]any)["podSecurityContext"], name)
	}
}

func TestConvertFSGroupTriggers(t *testing.T) {
	for _, tc := range []struct {
		name, pod, container string
		helper               bool
		groups               []string
	}{
		{"no fsGroup", "{runAsUser: 1000}", "{}", false, nil},
		{"root", "{fsGroup: 1000}", "{runAsUser: 0}", false, nil},
		{"image user unknown", "{fsGroup: 1000}", "{}", false, nil},
		{"primary group", "{fsGroup: 1000, runAsUser: 1000, runAsGroup: 1000}", "{}", true, nil},
		{"other primary group", "{fsGroup: 2000, runAsUser: 1000, runAsGroup: 1000}", "{}", true, []string{"2000"}},
		{"root group", "{fsGroup: 0, runAsNonRoot: true}", "{}", true, []string{"0"}},
		{"supplemental", "{fsGroup: 2000, runAsUser: 1000, supplementalGroups: [3000, 2000]}", "{}", true, []string{"3000", "2000"}},
		{"supplemental only", "{supplementalGroups: [3000]}", "{}", false, []string{"3000"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := reloadCompose(t, convertManifest(t, fsGroupPod(tc.pod, tc.container)))
			_, present := p.Services["app-volume-permissions"]
			assert.Equal(t, tc.helper, present)
			assert.Equal(t, tc.groups, []string(p.Services["app"].GroupAdd))
			assert.Equal(t, tc.helper, p.Services["app"].Volumes[0].Volume.NoCopy)
		})
	}
}

func TestConvertFSGroupClaimTemplates(t *testing.T) {
	p := reloadCompose(t, convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "db", `replicas: 2
serviceName: peers
volumeClaimTemplates:
- metadata: {name: data}
  spec: {accessModes: [ReadWriteOnce]}`, `securityContext: {runAsUser: 1001, runAsGroup: 1001, fsGroup: 1001}
containers:
- name: db
  image: busybox
  volumeMounts:
  - {name: data, mountPath: /data}
  - {name: work, mountPath: /tmp, subPath: tmp}
  - {name: work, mountPath: /conf, subPath: conf}
volumes: [{name: work, emptyDir: {}}]`)))
	for name, claim := range map[string]string{"db-0": "data", "db-1": "data-db-1"} {
		helper := p.Services[name+"-volume-permissions"]
		var sources []string
		for _, v := range helper.Volumes {
			sources = append(sources, v.Source)
		}
		assert.Equal(t, []string{name + "-work-conf", name + "-work-tmp", claim}, sources)
		assert.Equal(t, types.ShellCommand{"sh", "-c", "chmod 0777 /teachart-volumes/0 /teachart-volumes/1 && chgrp 1001 /teachart-volumes/2 && chmod g+rwxs /teachart-volumes/2"}, helper.Command)
	}
}
