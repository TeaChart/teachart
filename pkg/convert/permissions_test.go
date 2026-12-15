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
	assert.Equal(t, types.ShellCommand{"chmod", "0777", "/tmp", "/var/lib/grafana", "/var/lib/grafana-search"}, helper.Command)
	assert.Equal(t, map[string]any{"composeOnly": true}, helper.Extensions[kubeKey])
	assert.Equal(t, "service_completed_successfully", app.DependsOn[permissions].Condition)
	assert.True(t, app.DependsOn[permissions].Required)
	require.Len(t, helper.Volumes, 3)
	paths := map[string]string{}
	for _, mount := range app.Volumes {
		paths[mount.Target] = mount.Source
	}
	for _, mount := range helper.Volumes {
		require.NotEmpty(t, mount.Source)
		assert.Equal(t, paths[mount.Target], mount.Source)
		assert.Contains(t, project.Volumes, mount.Source)
		assert.False(t, mount.ReadOnly)
		assert.True(t, mount.Volume.NoCopy)
	}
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
  - {name: other, mountPath: /other}
volumes:
- {name: tmp, emptyDir: {}}
- {name: storage, emptyDir: {}}
- {name: search, emptyDir: {}}
- {name: other, persistentVolumeClaim: {claimName: other}}`))
	require.Empty(t, r.Warnings)
	assert.NotContains(t, r.ServiceIdentities, "grafana-volume-permissions")
	assert.Equal(t, "default/Deployment/grafana/emptyDir/search", r.VolumeOwners["grafana-search"])
	project := reloadCompose(t, r)
	assert.Equal(t, "472:472", project.Services["grafana"].User)
	checkGrafanaPermissions(t, project, "grafana")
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
  volumeMounts: [{name: cache, mountPath: /cache, readOnly: true}]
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
	assert.NotEqual(t, helper.Volumes[0].Target, helper.Volumes[1].Target)
	assert.True(t, project.Services["web-app"].Volumes[0].ReadOnly)
	assert.Equal(t, conditionCompleted, project.Services["web-app"].DependsOn["web-init-prep"].Condition)
	for _, name := range []string{"web-init-prep", "web-app", "web-sidecar", "web-proxy"} {
		assert.Equal(t, conditionCompleted, project.Services[name].DependsOn[helperName].Condition, name)
	}
}

func TestConvertVolumePermissionsPerReplica(t *testing.T) {
	set := workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: peers", `securityContext: {fsGroup: 472}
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
		{"fsGroup", "{fsGroup: 472}", "{}", true},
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
