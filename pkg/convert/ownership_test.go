package convert

import (
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convertRelease(t *testing.T, previous map[string]string, manifests ...string) *Result {
	t.Helper()
	before := maps.Clone(previous)
	r, err := Convert([]Input{{Name: "release.yaml", Content: joinDocs(manifests...)}}, Options{
		ProjectName: "demo", Namespace: "team", PreviousVolumeOwners: previous,
	})
	require.NoError(t, err)
	require.Equal(t, before, previous)
	require.Len(t, r.ServiceIdentities, len(r.Project.Services))
	for name := range r.Project.Volumes {
		require.NotEmpty(t, r.VolumeOwners[name])
	}
	return r
}

func statefulRelease(name string, replicas int) string {
	return workloadManifest("apps/v1", "StatefulSet", name, fmt.Sprintf(`replicas: %d
serviceName: peers
volumeClaimTemplates:
- metadata: {name: data}
  spec: {accessModes: [ReadWriteOnce]}`, replicas), `containers:
- name: postgres
  image: postgres
  volumeMounts: [{name: data, mountPath: /data}]`)
}

func TestUpgradeRetainsVolumeOwners(t *testing.T) {
	alpha, beta := statefulRelease("alpha", 2), statefulRelease("beta", 2)
	first := convertRelease(t, nil, alpha, beta)
	require.Equal(t, map[string]string{
		"data":         "team/StatefulSet/alpha/0/data",
		"data-alpha-1": "team/StatefulSet/alpha/1/data",
		"data-beta":    "team/StatefulSet/beta/0/data",
		"data-beta-1":  "team/StatefulSet/beta/1/data",
	}, first.VolumeOwners)
	second := convertRelease(t, first.VolumeOwners, beta)
	assert.Equal(t, []string{"data-beta", "data-beta-1"}, sortedKeys(second.Project.Volumes))
	assert.Equal(t, first.VolumeOwners, second.VolumeOwners)
	assert.NotContains(t, second.ServiceIdentities, "alpha-0")
	third := convertRelease(t, second.VolumeOwners, statefulRelease("gamma", 1), beta)
	assert.NotContains(t, third.Project.Volumes, "data")
	assert.Equal(t, "data-gamma", third.Project.Services["gamma"].Volumes[0].Source)
	for _, release := range []*Result{second, third} {
		assert.Equal(t, "data-beta", release.Project.Services["beta-0"].Volumes[0].Source)
		assert.Equal(t, "data-beta-1", release.Project.Services["beta-1"].Volumes[0].Source)
	}
	restored := convertRelease(t, third.VolumeOwners, beta, alpha)
	assert.Equal(t, "data", restored.Project.Services["alpha-0"].Volumes[0].Source)
	assert.Equal(t, "data-beta", restored.Project.Services["beta-0"].Volumes[0].Source)
}

func TestUpgradeReusesRecordedNamesBeforeAllocatingNewOnes(t *testing.T) {
	previous := map[string]string{
		"data":       "team/StatefulSet/removed/0/data",
		"data-new":   "team/StatefulSet/db/0/data",
		"data-new-1": "team/StatefulSet/removed/1/data",
	}
	r := convertRelease(t, previous, statefulRelease("new", 1), statefulRelease("db", 1))
	assert.Equal(t, "data-new-2", r.Project.Services["new"].Volumes[0].Source)
	assert.Equal(t, "team/StatefulSet/new/0/data", r.VolumeOwners["data-new-2"])
	assert.Equal(t, "data-new", r.Project.Services["db"].Volumes[0].Source)
	project := reloadCompose(t, r)
	ext := project.Services["db"].Extensions[kubeKey].(map[string]any)
	assert.Equal(t, map[string]any{"data": "data-new"}, ext["statefulSet"].(map[string]any)["volumes"])
}

func TestUpgradeScaleIdentities(t *testing.T) {
	var previous map[string]string
	for _, count := range []int{1, 2, 1} {
		r := convertRelease(t, previous, statefulRelease("db", count))
		require.Len(t, r.Project.Volumes, count)
		for i := range count {
			name := "db"
			id := ServiceIdentity{Workload: "team/StatefulSet/db", Container: "postgres"}
			if count > 1 {
				name = fmt.Sprintf("db-%d", i)
				id.Ordinal = &i
			}
			assert.Equal(t, id, r.ServiceIdentities[name])
			volume := r.Project.Services[name].Volumes[0].Source
			assert.Equal(t, []string{"data", "data-db-1"}[i], volume)
			assert.Equal(t, fmt.Sprintf("team/StatefulSet/db/%d/data", i), r.VolumeOwners[volume])
		}
		previous = r.VolumeOwners
	}
}

func TestUpgradeReservesStandaloneAndSharedVolumes(t *testing.T) {
	const pod = `apiVersion: v1
kind: Pod
metadata: {name: worker, namespace: jobs}
spec:
  initContainers:
  - name: prep
    image: busybox
    volumeMounts: &mounts
    - {name: store, mountPath: /data}
    - {name: scratch, mountPath: /tmp}
  containers:
  - name: app
    image: busybox
    volumeMounts: *mounts
  volumes:
  - {name: store, persistentVolumeClaim: {claimName: data}}
  - {name: scratch, emptyDir: {}}`
	const pvc = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data, namespace: jobs}
spec: {accessModes: [ReadWriteMany]}`
	previous := map[string]string{"data": "team/StatefulSet/old/0/data", "worker-scratch": "team/PersistentVolumeClaim/worker-scratch"}
	r := convertRelease(t, previous, pod, pvc)
	assert.Equal(t, "jobs/PersistentVolumeClaim/data", r.VolumeOwners["data-1"])
	assert.Equal(t, "jobs/Pod/worker/emptyDir/scratch", r.VolumeOwners["worker-scratch-1"])
	assert.Equal(t, map[string]ServiceIdentity{
		"worker":           {Workload: "jobs/Pod/worker", Container: "app"},
		"worker-init-prep": {Workload: "jobs/Pod/worker", Container: "prep", Init: true},
	}, r.ServiceIdentities)
	next := convertRelease(t, r.VolumeOwners, pvc, pod)
	for _, svc := range next.Project.Services {
		require.Len(t, svc.Volumes, 2)
		assert.Equal(t, "data-1", svc.Volumes[0].Source)
		assert.Equal(t, "worker-scratch-1", svc.Volumes[1].Source)
	}
	assert.Equal(t, []string{"data-1", "worker-scratch-1"}, sortedKeys(next.Project.Volumes))
}

func TestUpgradeSeparatesReplicaAndSameNamedWorkloadEmptyDirs(t *testing.T) {
	const pod = `initContainers:
- {name: prep, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
containers:
- {name: app, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
volumes: [{name: work, emptyDir: {}}]`
	expanded := workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: peers", pod)
	standalone := workloadManifest("apps/v1", "StatefulSet", "db-0", "replicas: 1\nserviceName: other", pod)
	first := convertRelease(t, nil, expanded, standalone)
	upgrade := convertRelease(t, first.VolumeOwners, standalone, expanded)
	for _, r := range []*Result{first, upgrade} {
		require.Equal(t, map[string]string{
			"db-0-work":   "team/StatefulSet/db/0/emptyDir/work",
			"db-1-work":   "team/StatefulSet/db/1/emptyDir/work",
			"db-0-work-1": "team/StatefulSet/db-0/emptyDir/work",
		}, r.VolumeOwners)
		require.Len(t, r.Project.Volumes, 3)
		require.Len(t, r.Project.Services, 6)
		for name, service := range r.Project.Services {
			id := r.ServiceIdentities[name]
			want := "db-0-work-1"
			if id.Workload == "team/StatefulSet/db" {
				require.NotNil(t, id.Ordinal)
				want = fmt.Sprintf("db-%d-work", *id.Ordinal)
			}
			require.Len(t, service.Volumes, 1)
			assert.Equal(t, want, service.Volumes[0].Source, name)
		}
	}
}

func TestExpandedDeploymentServiceIdentities(t *testing.T) {
	r := convertRelease(t, nil, workloadManifest("apps/v1", "Deployment", "api", "replicas: 2", `initContainers:
- name: bootstrap
  image: busybox
  env: [{name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}]
  volumeMounts: [{name: scratch, mountPath: /tmp}]
containers:
- {name: server, image: nginx, volumeMounts: [{name: scratch, mountPath: /tmp}]}
- {name: proxy, image: nginx}
volumes: [{name: scratch, emptyDir: {}}]`))
	assert.Equal(t, map[string]string{
		"api-0-scratch": "team/Deployment/api/0/emptyDir/scratch",
		"api-1-scratch": "team/Deployment/api/1/emptyDir/scratch",
	}, r.VolumeOwners)
	for i := range 2 {
		for _, container := range []string{"bootstrap", "server", "proxy"} {
			id := ServiceIdentity{Workload: "team/Deployment/api", Ordinal: &i, Container: container, Init: container == "bootstrap"}
			prefix := fmt.Sprintf("api-%d-", i)
			if id.Init {
				prefix += "init-"
			}
			assert.Equal(t, id, r.ServiceIdentities[prefix+container])
		}
	}
}
