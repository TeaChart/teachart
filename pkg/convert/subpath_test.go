package convert

import (
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumeSources(svc types.ServiceConfig) map[string]string {
	sources := map[string]string{}
	for _, v := range svc.Volumes {
		sources[v.Target] = v.Source
	}
	return sources
}

func TestConvertEmptyDirSubPaths(t *testing.T) {
	r := convertManifest(t, deployment("web", `securityContext: {runAsUser: 1001}
initContainers:
- name: prep
  image: busybox
  volumeMounts: [{name: work, mountPath: /prep, subPath: conf}]
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: work, mountPath: /tmp, subPath: tmp}
  - {name: work, mountPath: /conf, subPath: ./conf/, readOnly: true}
  - {name: work, mountPath: /nested, subPath: a/b}
  - {name: work, mountPath: /dash, subPath: a-b}
volumes: [{name: work, emptyDir: {}}]`))
	assert.Empty(t, r.Warnings)
	p := reloadCompose(t, r)
	web := volumeSources(p.Services["web"])
	assert.Equal(t, map[string]string{"/tmp": "web-work-tmp", "/conf": "web-work-conf", "/nested": "web-work-a-b-c14cddc0", "/dash": "web-work-a-b"}, web)
	assert.Equal(t, web["/conf"], volumeSources(p.Services["web-init-prep"])["/prep"])
	assert.True(t, p.Services["web"].Volumes[1].ReadOnly)
	require.Len(t, p.Volumes, 4)
	require.Len(t, p.Services["web-volume-permissions"].Volumes, 4)
	for name, v := range p.Volumes {
		assert.Equal(t, map[string]any{"emptyDir": true}, v.Extensions[kubeKey], name)
	}
	assert.Equal(t, "default/Deployment/web/emptyDir/work/a/b", r.VolumeOwners[web["/nested"]])
}

func TestConvertEmptyDirOverlappingSubPaths(t *testing.T) {
	for name, tc := range map[string]struct {
		mounts, warning string
		kept            int
	}{
		"whole":       {"[{name: work, mountPath: /all}, {name: work, mountPath: /tmp, subPath: tmp}]", "subPath tmp overlaps another mount of the same emptyDir", 1},
		"nested":      {"[{name: work, mountPath: /a, subPath: a}, {name: work, mountPath: /b, subPath: a/b}]", "subPath a/b overlaps another mount of the same emptyDir", 0},
		"subPathExpr": {"[{name: work, mountPath: /a, subPath: a}, {name: work, mountPath: /b, subPathExpr: $(POD)}]", "subPathExpr on an emptyDir is not supported", 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, deployment("web", `containers: [{name: web, image: nginx, volumeMounts: `+tc.mounts+`}]
volumes: [{name: work, emptyDir: {}}]`))
			assert.Equal(t, 1, countWarnings(r, WarningSkip, "skipped volume mount work of service web: "+tc.warning))
			assert.Len(t, r.Project.Services["web"].Volumes, tc.kept)
		})
	}
}

func TestConvertMemoryEmptyDirSubPaths(t *testing.T) {
	r := convertManifest(t, deployment("web", `containers:
- name: web
  image: nginx
  volumeMounts: [{name: work, mountPath: /run, subPath: run}, {name: work, mountPath: /tmp, subPath: tmp}]
- name: sidecar
  image: busybox
  volumeMounts: [{name: work, mountPath: /run, subPath: run}]
volumes: [{name: work, emptyDir: {medium: Memory}}]`))
	mounts := r.Project.Services["web-web"].Volumes
	assert.Equal(t, "web-work-run", mounts[0].Source)
	assert.Equal(t, types.VolumeTypeTmpfs, mounts[1].Type)
	assert.Equal(t, 1, countWarnings(r, WarningNotice, "emptyDir work (subPath run) of Deployment web uses a named volume instead of medium Memory because Compose services cannot share tmpfs"))
}

func TestConvertScaledEmptyDirSubPaths(t *testing.T) {
	r := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", `securityContext: {runAsUser: 1000}
containers: [{name: web, image: nginx, volumeMounts: [{name: work, mountPath: /tmp, subPath: tmp}]}]
volumes: [{name: work, emptyDir: {}}]`))
	require.Len(t, r.Project.Services["web"].Volumes, 1)
	assert.Empty(t, r.Project.Services["web"].Volumes[0].Source)
	assert.Equal(t, 1, countWarnings(r, WarningNotice, "emptyDir work (subPath tmp) of replicated Deployment web: Compose does not adjust non-root write permissions on per-replica anonymous volumes"))
}

func TestUpgradeRetainsEmptyDirSubPathVolumes(t *testing.T) {
	pod := func(mounts string) string {
		return deployment("web", `containers: [{name: web, image: nginx, volumeMounts: `+mounts+`}]
volumes: [{name: work, emptyDir: {}}, {name: work-tmp, emptyDir: {}}]`)
	}
	first := convertRelease(t, nil, pod("[{name: work, mountPath: /tmp, subPath: tmp}, {name: work, mountPath: /ro, subPath: tmp, readOnly: true}]"))
	assert.Equal(t, map[string]string{"web-work-tmp": "team/Deployment/web/emptyDir/work/tmp"}, first.VolumeOwners)
	second := convertRelease(t, first.VolumeOwners, pod("[{name: work-tmp, mountPath: /other}, {name: work-tmp, mountPath: /ro}, {name: work, mountPath: /tmp, subPath: tmp}, {name: work, mountPath: /cache, subPath: tmp}]"))
	assert.Equal(t, map[string]string{"/tmp": "web-work-tmp", "/cache": "web-work-tmp", "/other": "web-work-tmp-1", "/ro": "web-work-tmp-1"}, volumeSources(second.Project.Services["web"]))
}
