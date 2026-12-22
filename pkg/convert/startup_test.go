package convert

import (
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startupManifests() []string {
	const (
		probed    = "containers:\n- {name: main, image: busybox, livenessProbe: {exec: {command: [check]}}}\n"
		inits     = "initContainers:\n- {name: first, image: busybox}\n- {name: second, image: busybox}\n"
		nonRoot   = "securityContext: {runAsUser: 1000}\nvolumes: [{name: work, emptyDir: {}}]\n"
		mounted   = "containers:\n- {name: main, image: busybox, volumeMounts: [{name: work, mountPath: /work}, {name: work, mountPath: /alias}], livenessProbe: {exec: {command: [check]}}}\n"
		oneProbed = "containers:\n- {name: main, image: busybox}\n- {name: probed, image: busybox, livenessProbe: {exec: {command: [check]}}}\n"
	)
	job := func(name, podSpec string) string {
		return workloadManifest("batch/v1", "Job", name, "", "restartPolicy: Never\n"+podSpec)
	}
	return []string{
		workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: db", nonRoot+mounted),
		deployment("proxy", oneProbed),
		deployment("cache", "containers:\n- {name: main, image: busybox}"),
		workloadManifest("apps/v1", "Deployment", "idle", "replicas: 0", probed),
		podManifest("once", "restartPolicy: Never\n"+probed),
		job("report", probed),
		deployment("app", nonRoot+inits+mounted),
		workloadManifest("apps/v1", "StatefulSet", "worker", "replicas: 2\nserviceName: worker", inits+probed),
		job("seed", inits+probed),
		withAnnotation(job("migrate", inits+probed), hookAnnotation, hookPreInstall),
		withAnnotation(job("notify", inits+probed), hookAnnotation, hookPostInstall),
	}
}

func assertNoDependencyCycle(t *testing.T, project *types.Project) {
	t.Helper()
	done := map[string]bool{}
	var visit func(name string, path []string)
	visit = func(name string, path []string) {
		require.NotContains(t, path, name, "dependency cycle")
		if done[name] {
			return
		}
		for dependency := range project.Services[name].DependsOn {
			require.Contains(t, project.Services, dependency)
			visit(dependency, append(slices.Clone(path), name))
		}
		done[name] = true
	}
	for name := range project.Services {
		visit(name, nil)
	}
}

func TestInitContainersWaitForHealthyWorkloads(t *testing.T) {
	project := convertManifest(t, joinDocs(startupManifests()...)).Project
	assertNoDependencyCycle(t, project)

	healthy := []string{"db-0", "db-1", "proxy-probed"}
	waiting := []string{"app-init-first", "notify-init-first", "seed-init-first", "worker-0-init-first", "worker-1-init-first"}
	for name, svc := range project.Services {
		var optional []string
		for dependency, config := range svc.DependsOn {
			if !config.Required {
				assert.Equal(t, types.ServiceConditionHealthy, config.Condition, name)
				optional = append(optional, dependency)
			}
		}
		recorded := svc.Extensions[kubeKey].(map[string]any)["composeOnlyDependsOn"]
		if slices.Contains(waiting, name) {
			assert.ElementsMatch(t, healthy, optional, name)
			assert.Equal(t, healthy, recorded, name)
		} else {
			assert.Empty(t, optional, name)
			assert.Nil(t, recorded, name)
		}
	}
	assert.Equal(t, conditionCompleted, project.Services["app-init-second"].DependsOn["app-init-first"].Condition)
	assert.Equal(t, types.ServiceConditionHealthy, project.Services["worker-1-init-first"].DependsOn["worker-0"].Condition)
}

func TestWaitingForHealthyWorkloadsIgnoresManifestOrder(t *testing.T) {
	manifests := startupManifests()
	want, err := convertManifest(t, joinDocs(manifests...)).MarshalYAML()
	require.NoError(t, err)
	slices.Reverse(manifests)
	got, err := convertManifest(t, joinDocs(manifests...)).MarshalYAML()
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))
}

func TestWaitingKeepsPodIPMetadata(t *testing.T) {
	project := convertManifest(t, joinDocs(
		deployment("db", "containers:\n- {name: main, image: busybox, livenessProbe: {exec: {command: [check]}}}"),
		deployment("app", "initContainers:\n- {name: prep, image: busybox, env: [{name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}]}\ncontainers:\n- {name: main, image: busybox}"),
	)).Project
	init := project.Services["app-init-prep"]
	assert.Equal(t, []string{"db"}, init.Extensions[kubeKey].(map[string]any)["composeOnlyDependsOn"])
	require.NotNil(t, init.Environment["IP"])
	assert.True(t, strings.HasPrefix(*init.Environment["IP"], "10.213."))
}

func TestSelectedServiceStartsAwaitedWorkloads(t *testing.T) {
	project := convertManifest(t, joinDocs(startupManifests()...)).Project
	for name, want := range map[string][]string{
		"app": {
			"app", "app-init-first", "app-init-second", "app-volume-permissions",
			"db-0", "db-0-volume-permissions", "db-1", "db-1-volume-permissions", "proxy-probed",
			"migrate", "migrate-init-first", "migrate-init-second",
		},
		"cache": {"cache", "migrate", "migrate-init-first", "migrate-init-second"},
	} {
		selected, err := project.WithSelectedServices([]string{name})
		require.NoError(t, err)
		assert.ElementsMatch(t, want, selected.ServiceNames(), name)
	}
}
