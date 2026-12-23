package convert

import (
	"strings"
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

func claimedDeployment(name, mounts string) string {
	return deployment(name, "containers: [{name: web, image: nginx, volumeMounts: "+mounts+"}]\nvolumes: [{name: data, persistentVolumeClaim: {claimName: shared}}]")
}

func claimedStatefulSet(mounts string) string {
	return workloadManifest("apps/v1", "StatefulSet", "web", "serviceName: web\nvolumeClaimTemplates: [{metadata: {name: data}}]", "containers: [{name: web, image: nginx, volumeMounts: "+mounts+"}]")
}

func TestConvertPersistentClaimSubPaths(t *testing.T) {
	manifests := map[string]func(string) string{
		"shared": func(mounts string) string { return claimedDeployment("web", mounts) },
		"data":   claimedStatefulSet,
	}
	for volume, manifest := range manifests {
		t.Run(volume, func(t *testing.T) {
			r := convertManifest(t, manifest(`[{name: data, mountPath: /pg, subPath: ./pg/}, {name: data, mountPath: /conf, subPath: a/b, readOnly: true}, {name: data, mountPath: /all}, {name: data, mountPath: /dot, subPath: .}]`))
			assert.Empty(t, r.Warnings)
			p := reloadCompose(t, r)
			subPaths := map[string]string{}
			for _, mount := range p.Services["web"].Volumes {
				assert.Equal(t, volume, mount.Source)
				assert.Equal(t, mount.Volume.Subpath != "", mount.Volume.NoCopy, mount.Target)
				assert.Equal(t, mount.Target == "/conf", mount.ReadOnly)
				subPaths[mount.Target] = mount.Volume.Subpath
			}
			assert.Equal(t, map[string]string{"/pg": "pg", "/conf": "a/b", "/all": "", "/dot": ""}, subPaths)
			require.Len(t, p.Services["web-volume-permissions"].Volumes, 1)
			assert.False(t, p.Services["web-volume-permissions"].Volumes[0].ReadOnly)
			if volume == "data" {
				assert.Equal(t, map[string][]string{"data": {"a/b", "pg"}}, r.SubPathVolumes)
			} else {
				assert.Empty(t, r.SubPathVolumes)
			}

			for _, subPath := range []string{"/pg", "../pg", "a/../b", "a/.."} {
				r := convertManifest(t, manifest("[{name: data, mountPath: /pg, subPath: "+subPath+"}, {name: data, mountPath: /all}]"))
				assert.Equal(t, []Warning{{WarningSkip, "skipped volume mount data of service web: subPath " + subPath + ` must be a relative path without ".."`}}, r.Warnings)
				require.Len(t, r.Project.Services["web"].Volumes, 1)
				assert.NotContains(t, r.Project.Services, "web-volume-permissions")
				assert.Empty(t, r.SubPathVolumes)
			}
		})
	}

	for volume, warning := range map[string]string{
		"shared": "skipped subPathExpr $(POD) of volume mount data in service web: the whole volume is mounted instead",
		"data":   "skipped subPath $(POD) of volume claim template data in StatefulSet web: the whole volume is mounted instead",
	} {
		r := convertManifest(t, manifests[volume]("[{name: data, mountPath: /pg, subPathExpr: $(POD)}]"))
		assert.Equal(t, []Warning{{WarningSkip, warning}}, r.Warnings)
		mounts := r.Project.Services["web"].Volumes
		require.Len(t, mounts, 1)
		assert.Equal(t, &types.ServiceVolumeVolume{}, mounts[0].Volume)
	}
}

func TestClaimSubPathHelper(t *testing.T) {
	pod := func(security string) string {
		return deployment("web", security+`
initContainers: [{name: prep, image: busybox, volumeMounts: [{name: data, mountPath: /x, subPath: "it's $d"}]}]
containers:
- name: web
  image: nginx
  volumeMounts: [{name: data, mountPath: /data, subPath: a/b}, {name: data, mountPath: /other, subPath: a/c}, {name: work, mountPath: /work}, {name: work, mountPath: /alias}]
volumes: [{name: data, persistentVolumeClaim: {claimName: shared}}, {name: work, emptyDir: {}}]`)
	}
	const dirs = `for dir in '/teachart-volumes/%/a' '/teachart-volumes/%/a/b' '/teachart-volumes/%/a/c' '/teachart-volumes/%/it'\''s $d'; do
  if [ -e "$dir" ]; then continue; fi
`
	const create = "  mkdir \"$dir\" || [ -e \"$dir\" ]\ndone\n"
	for name, tc := range map[string]struct {
		security, script string
		volumes          []string
	}{
		"root":              {"", "set -eu\numask 0\n" + strings.ReplaceAll(dirs, "%", "0") + create, []string{"shared"}},
		"root with fsGroup": {"securityContext: {runAsUser: 0, fsGroup: 2000}", "set -eu\numask 0\n" + strings.ReplaceAll(dirs, "%", "0") + create, []string{"shared"}},
		"non-root":          {"securityContext: {runAsUser: 1000}", "set -eu\nchmod 0777 /teachart-volumes/0\numask 0\n" + strings.ReplaceAll(dirs, "%", "1") + create, []string{"web-work", "shared"}},
		"non-root + fsGroup": {"securityContext: {runAsUser: 1000, fsGroup: 2000}", "set -eu\nchmod 0777 /teachart-volumes/0\n" + strings.ReplaceAll(dirs, "%", "1") + `  if mkdir "$dir"; then
    chgrp 2000 "$dir"
    chmod g+rwxs "$dir"
  else
    [ -e "$dir" ]
  fi
done
`, []string{"web-work", "shared"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, pod(tc.security))
			assert.Empty(t, r.Warnings)
			p := reloadCompose(t, r)
			assertNoDependencyCycle(t, p)
			helper := p.Services["web-volume-permissions"]
			assert.Equal(t, types.ShellCommand{"sh", "-c", tc.script}, helper.Command)
			var sources []string
			for _, mount := range helper.Volumes {
				sources = append(sources, mount.Source)
				assert.Empty(t, mount.Volume.Subpath)
			}
			assert.Equal(t, tc.volumes, sources)
			for _, service := range []string{"web", "web-init-prep"} {
				assert.Equal(t, conditionCompleted, p.Services[service].DependsOn["web-volume-permissions"].Condition, service)
				assert.Equal(t, name == "non-root + fsGroup", len(p.Services[service].GroupAdd) > 0, service)
			}
		})
	}
}

func TestClaimSubPathGuard(t *testing.T) {
	manifest := func(subPath string) string {
		return workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: db\nvolumeClaimTemplates: [{metadata: {name: data}}]",
			"containers: [{name: db, image: postgres, volumeMounts: [{name: data, mountPath: /pg, subPath: "+subPath+"}, {name: data, mountPath: /conf, subPath: a/conf}]}]")
	}
	upgrade := func(owners map[string]string, subPaths map[string][]string, subPath string) *Result {
		r, err := Convert([]Input{{Name: "release.yaml", Content: manifest(subPath)}}, Options{
			ProjectName: "demo", PreviousVolumeOwners: owners, PreviousSubPathVolumes: subPaths,
		})
		require.NoError(t, err)
		return r
	}
	requireGuard := func(r *Result, service, args string) {
		t.Helper()
		script := r.Project.Services[service+"-volume-permissions"].Command[2]
		call := "\nguard " + args + "\n"
		require.Contains(t, script, call)
		assert.Less(t, strings.Index(script, call), strings.Index(script, "mkdir "))
	}

	first := upgrade(nil, nil, "pg")
	recorded := map[string][]string{"data": {"a/conf", "pg"}, "data-db-1": {"a/conf", "pg"}}
	assert.Equal(t, recorded, first.SubPathVolumes)
	requireGuard(first, "db-0", "'data' /teachart-volumes/0 'a/conf' 'pg'")
	requireGuard(first, "db-1", "'data-db-1' /teachart-volumes/0 'a/conf' 'pg'")
	helper := reloadCompose(t, first).Services["db-0-volume-permissions"]
	assert.Equal(t, types.NewMappingWithEquals([]string{"COMPOSE_PROJECT_NAME=demo"}), helper.Environment)
	assert.Equal(t, first.Project.Services["db-0-volume-permissions"].Command, helper.Command)

	same := upgrade(first.VolumeOwners, first.SubPathVolumes, "pg")
	assert.Equal(t, recorded, same.SubPathVolumes)
	assert.Equal(t, first.Project.Services, same.Project.Services)

	moved := upgrade(first.VolumeOwners, first.SubPathVolumes, "new")
	assert.Equal(t, recorded, first.SubPathVolumes)
	assert.Equal(t, []string{"a/conf", "new", "pg"}, moved.SubPathVolumes["data"])
	requireGuard(moved, "db-0", "'data' /teachart-volumes/0 'a/conf' 'new' 'pg'")
	assert.NotContains(t, moved.Project.Services["db-0-volume-permissions"].Command[2], "/teachart-volumes/0/pg")
	again := upgrade(moved.VolumeOwners, moved.SubPathVolumes, "new")
	assert.Equal(t, moved.Project.Services, again.Project.Services)

	mixed := upgrade(first.VolumeOwners, map[string][]string{"data": {"pg"}, "gone": {"x"}}, "pg")
	assert.Equal(t, map[string][]string{"data": {"a/conf", "pg"}, "gone": {"x"}}, mixed.SubPathVolumes)
	assert.NotContains(t, mixed.Project.Services, "db-1-volume-permissions")
	assert.Empty(t, mixed.Project.Services["db-1"].Volumes[0].Volume.Subpath)
	require.Len(t, mixed.Warnings, 1)

	standalone := convertManifest(t, claimedDeployment("db", "[{name: data, mountPath: /pg, subPath: pg}]"))
	helper = standalone.Project.Services["db-volume-permissions"]
	assert.NotContains(t, helper.Command[2], "guard")
	assert.Empty(t, helper.Environment)
}
