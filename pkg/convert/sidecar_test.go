// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	proxySidecar  = "- {name: proxy, image: busybox, restartPolicy: Always}\n"
	logsSidecar   = "- {name: logs, image: busybox, restartPolicy: Always}\n"
	prepareInit   = "- {name: prepare, image: busybox}\n"
	mainContainer = "containers:\n- {name: main, image: busybox}\n"
)

func requiredDependencies(conditions map[string]string) types.DependsOnConfig {
	dependencies := types.DependsOnConfig{}
	for name, condition := range conditions {
		dependencies[name] = types.ServiceDependency{Condition: condition, Required: true}
	}
	return dependencies
}

func TestNativeSidecarStartup(t *testing.T) {
	const (
		started = types.ServiceConditionStarted
		proxy   = "web-init-proxy"
		logs    = "web-init-logs"
		prepare = "web-init-prepare"
	)
	kinds := map[string]struct {
		manifest    func(podSpec string) string
		initRestart string
		mainRestart string
	}{
		"Deployment": {func(pod string) string { return deployment("web", pod) }, "on-failure", "always"},
		"StatefulSet": {func(pod string) string {
			return workloadManifest("apps/v1", "StatefulSet", "web", "serviceName: web", pod)
		}, "on-failure", "always"},
		"DaemonSet": {func(pod string) string {
			return workloadManifest("apps/v1", "DaemonSet", "web", "", pod)
		}, "on-failure", "always"},
		"ReplicaSet": {func(pod string) string {
			return workloadManifest("apps/v1", "ReplicaSet", "web", "replicas: 1", pod)
		}, "on-failure", "always"},
		"Pod": {func(pod string) string { return podManifest("web", pod) }, "on-failure", "always"},
		"Pod that never restarts": {func(pod string) string {
			return podManifest("web", "restartPolicy: Never\n"+pod)
		}, "no", "no"},
	}
	orders := map[string]struct {
		inits string
		want  map[string]map[string]string
	}{
		"before an init container": {proxySidecar + prepareInit, map[string]map[string]string{
			proxy:   {},
			prepare: {proxy: started},
			"web":   {proxy: started, prepare: conditionCompleted},
		}},
		"after an init container": {prepareInit + proxySidecar, map[string]map[string]string{
			prepare: {},
			proxy:   {prepare: conditionCompleted},
			"web":   {prepare: conditionCompleted, proxy: started},
		}},
		"several sidecars": {proxySidecar + prepareInit + logsSidecar, map[string]map[string]string{
			proxy:   {},
			prepare: {proxy: started},
			logs:    {prepare: conditionCompleted},
			"web":   {proxy: started, prepare: conditionCompleted, logs: started},
		}},
	}
	for kind, workload := range kinds {
		for order, tc := range orders {
			t.Run(kind+"/"+order, func(t *testing.T) {
				r := convertManifest(t, workload.manifest("initContainers:\n"+tc.inits+mainContainer))
				assert.Empty(t, r.Skipped())
				require.ElementsMatch(t, sortedKeys(tc.want), r.Project.ServiceNames())
				for name, conditions := range tc.want {
					svc := r.Project.Services[name]
					if len(conditions) == 0 {
						assert.Empty(t, svc.DependsOn, name)
					} else {
						assert.Equal(t, requiredDependencies(conditions), svc.DependsOn, name)
					}
					container := svc.Extensions[kubeKey].(map[string]any)["container"]
					switch name {
					case proxy, logs:
						assert.Equal(t, "always", svc.Restart, name)
						assert.Equal(t, true, container.(map[string]any)["sidecar"], name)
					case prepare:
						assert.Equal(t, workload.initRestart, svc.Restart, name)
						assert.NotContains(t, container, "sidecar", name)
					default:
						assert.Equal(t, workload.mainRestart, svc.Restart, name)
						assert.NotContains(t, container, "sidecar", name)
					}
				}
			})
		}
	}
}

func TestNativeSidecarProbes(t *testing.T) {
	const (
		timing       = "initialDelaySeconds: 3, periodSeconds: 2, timeoutSeconds: 4, failureThreshold: 30"
		execStartup  = "startupProbe: {exec: {command: [ready]}, " + timing + "}"
		execLiveness = "livenessProbe: {exec: {command: [alive]}}"
		grpcStartup  = "startupProbe: {grpc: {port: 9000}}"
		grpcWarning  = "skip: skipped grpc startupProbe of service web-init-proxy: only exec, httpGet and tcpSocket probes are converted"
	)
	type timings struct {
		interval, timeout, start time.Duration
		retries                  uint64
	}
	fromStartup := timings{2 * time.Second, 4 * time.Second, 3 * time.Second, 30}
	networkStartup := timings{2 * time.Second, 9 * time.Second, 3 * time.Second, 30}
	for name, tc := range map[string]struct {
		probes    string
		condition string
		command   string
		network   bool
		timings   timings
		saved     []string
		warnings  []string
	}{
		"exec startup": {
			probes: execStartup, condition: types.ServiceConditionHealthy, command: "ready",
			timings: fromStartup, saved: []string{"startupProbe"},
		},
		"httpGet startup": {
			probes: "startupProbe: {httpGet: {port: 8080}, " + timing + "}", condition: types.ServiceConditionHealthy, network: true,
			timings: networkStartup, saved: []string{"startupProbe"},
		},
		"tcpSocket startup": {
			probes: "startupProbe: {tcpSocket: {port: 8080}, " + timing + "}", condition: types.ServiceConditionHealthy, network: true,
			timings: networkStartup, saved: []string{"startupProbe"},
		},
		"liveness only": {
			probes: execLiveness, condition: types.ServiceConditionStarted, command: "alive",
			timings: timings{10 * time.Second, time.Second, 0, 3}, saved: []string{"livenessProbe"},
		},
		"network liveness only": {
			probes: "livenessProbe: {tcpSocket: {port: 8080}}", condition: types.ServiceConditionStarted, network: true,
			timings: timings{10 * time.Second, 6 * time.Second, 0, 3}, saved: []string{"livenessProbe"},
		},
		"all probes": {
			probes:    execStartup + ", " + execLiveness + ", readinessProbe: {exec: {command: [serving]}}",
			condition: types.ServiceConditionHealthy, command: "ready",
			timings: fromStartup, saved: []string{"startupProbe", "livenessProbe", "readinessProbe"},
		},
		"readiness only": {
			probes: "readinessProbe: {exec: {command: [serving]}}", condition: types.ServiceConditionStarted,
			saved: []string{"readinessProbe"},
		},
		"grpc startup": {
			probes: grpcStartup, condition: types.ServiceConditionStarted,
			saved: []string{"startupProbe"}, warnings: []string{grpcWarning},
		},
		"grpc startup and liveness": {
			probes: grpcStartup + ", " + execLiveness, condition: types.ServiceConditionStarted, command: "alive",
			timings: timings{10 * time.Second, time.Second, 0, 3}, saved: []string{"startupProbe", "livenessProbe"},
			warnings: []string{grpcWarning},
		},
		"unknown port name": {
			probes: "startupProbe: {httpGet: {port: ready}}", condition: types.ServiceConditionStarted,
			saved:    []string{"startupProbe"},
			warnings: []string{`skip: skipped httpGet startupProbe of service web-init-proxy: the container has no port named "ready"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, deployment("web", "initContainers:\n- {name: proxy, image: busybox, restartPolicy: Always, "+tc.probes+"}\n"+prepareInit+mainContainer))
			assert.ElementsMatch(t, tc.warnings, warningStrings(r.Warnings))
			for _, dependent := range []string{"web-init-prepare", "web"} {
				assert.Equal(t, types.ServiceDependency{Condition: tc.condition, Required: true}, r.Project.Services[dependent].DependsOn["web-init-proxy"], dependent)
			}

			svc := r.Project.Services["web-init-proxy"]
			ext := svc.Extensions[kubeKey].(map[string]any)
			for _, probe := range []string{"startupProbe", "livenessProbe", "readinessProbe"} {
				if slices.Contains(tc.saved, probe) {
					assert.Contains(t, ext, probe)
				} else {
					assert.NotContains(t, ext, probe)
				}
			}
			if tc.command == "" && !tc.network {
				assert.Nil(t, svc.HealthCheck)
				assert.NotContains(t, ext, "composeOnlyHealthcheck")
				return
			}
			require.NotNil(t, svc.HealthCheck)
			assert.Equal(t, true, ext["composeOnlyHealthcheck"])
			if tc.network {
				assert.Contains(t, probeScript(t, svc), "8080")
				assert.Equal(t, conditionCompleted, svc.DependsOn[probeToolsName].Condition)
			} else {
				assert.Equal(t, types.HealthCheckTest{"CMD", tc.command}, svc.HealthCheck.Test)
			}
			got := timings{
				interval: time.Duration(*svc.HealthCheck.Interval),
				timeout:  time.Duration(*svc.HealthCheck.Timeout),
				retries:  *svc.HealthCheck.Retries,
			}
			if svc.HealthCheck.StartPeriod != nil {
				got.start = time.Duration(*svc.HealthCheck.StartPeriod)
			}
			assert.Equal(t, tc.timings, got)
		})
	}

	t.Run("pod IP", func(t *testing.T) {
		r := convertManifest(t, deployment("web", "initContainers:\n- {name: proxy, image: busybox, restartPolicy: Always, env: [{name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}], "+execStartup+"}\n"+mainContainer))
		svc := r.Project.Services["web-init-proxy"]
		require.NotNil(t, svc.HealthCheck)
		require.NotNil(t, svc.Environment["IP"])
		assert.NotEmpty(t, *svc.Environment["IP"])
		ext := svc.Extensions[kubeKey].(map[string]any)
		assert.Equal(t, true, ext["composeOnlyHealthcheck"])
		assert.Equal(t, true, ext["container"].(map[string]any)["sidecar"])
		assert.Contains(t, ext, "startupProbe")
	})

	t.Run("other containers", func(t *testing.T) {
		r := convertManifest(t, deployment("web", "initContainers:\n- {name: prepare, image: busybox, "+execLiveness+"}\ncontainers:\n- {name: main, image: busybox, "+execStartup+"}"))
		assert.Empty(t, r.Warnings)
		assert.Nil(t, r.Project.Services["web"].HealthCheck)
		assert.NotNil(t, r.Project.Services["web-init-prepare"].HealthCheck)
		for _, name := range []string{"web", "web-init-prepare"} {
			ext := r.Project.Services[name].Extensions[kubeKey]
			for _, key := range []string{"startupProbe", "livenessProbe", "composeOnlyHealthcheck"} {
				assert.NotContains(t, ext, key, name)
			}
		}
	})
}

func TestNativeSidecarReplicas(t *testing.T) {
	const pod = `initContainers:
- {name: proxy, image: busybox, restartPolicy: Always, resources: {limits: {memory: 64Mi}}}
` + prepareInit + mainContainer
	for _, replicas := range []int{0, 2} {
		t.Run(fmt.Sprintf("%d replicas", replicas), func(t *testing.T) {
			services := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", fmt.Sprintf("replicas: %d", replicas), pod)).Project.Services
			for _, name := range []string{"web", "web-init-proxy"} {
				require.NotNil(t, services[name].Deploy, name)
				assert.Equal(t, &replicas, services[name].Deploy.Replicas, name)
				if replicas == 0 {
					assert.Equal(t, new(0), services[name].Scale, name)
				} else {
					assert.Nil(t, services[name].Scale, name)
				}
			}
			require.NotNil(t, services["web-init-proxy"].Deploy.Resources.Limits)
			assert.Equal(t, types.UnitBytes(64<<20), services["web-init-proxy"].Deploy.Resources.Limits.MemoryBytes)
			prepare := services["web-init-prepare"]
			if replicas == 0 {
				require.NotNil(t, prepare.Deploy)
				assert.Equal(t, new(0), prepare.Deploy.Replicas)
				assert.Equal(t, new(0), prepare.Scale)
			} else {
				assert.Nil(t, prepare.Deploy)
			}
		})
	}

	t.Run("unset", func(t *testing.T) {
		services := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "", "initContainers:\n"+proxySidecar+mainContainer)).Project.Services
		assert.Nil(t, services["web"].Deploy)
		assert.Nil(t, services["web-init-proxy"].Deploy)
	})

	t.Run("0 replicas without a sidecar", func(t *testing.T) {
		web := reloadCompose(t, convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 0", mainContainer))).Services["web"]
		require.NotNil(t, web.Deploy)
		assert.Equal(t, new(0), web.Deploy.Replicas)
		assert.Equal(t, new(0), web.Scale)
	})

	t.Run("split StatefulSet", func(t *testing.T) {
		services := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: db", "initContainers:\n"+proxySidecar+mainContainer)).Project.Services
		for _, name := range []string{"db-0", "db-0-init-proxy", "db-1", "db-1-init-proxy"} {
			require.NotNil(t, services[name].Deploy, name)
			assert.Equal(t, new(1), services[name].Deploy.Replicas, name)
		}
		for _, name := range []string{"db-0", "db-1"} {
			assert.Equal(t, types.ServiceConditionStarted, services[name].DependsOn[name+"-init-proxy"].Condition)
		}
	})
}

func TestNativeSidecarInJob(t *testing.T) {
	const pod = "restartPolicy: Never\ninitContainers:\n" + proxySidecar + mainContainer
	job := workloadManifest("batch/v1", "Job", "task", "", pod)
	for name, tc := range map[string]struct {
		manifest string
		app      map[string]string
	}{
		"plain":       {job, nil},
		"pre-install": {withAnnotation(job, hookAnnotation, hookPreInstall), map[string]string{"task": conditionCompleted}},
	} {
		t.Run(name, func(t *testing.T) {
			r := convertManifest(t, joinDocs(tc.manifest, deployment("app", mainContainer)))
			assert.Equal(t, []string{
				"notice: service task-init-proxy is a sidecar of Job task and keeps running after the Job finishes; stop it manually",
			}, warningStrings(r.Warnings))
			services := r.Project.Services
			assert.Equal(t, "always", services["task-init-proxy"].Restart)
			assert.Empty(t, services["task-init-proxy"].DependsOn)
			assert.Equal(t, "no", services["task"].Restart)
			assert.Equal(t, requiredDependencies(map[string]string{"task-init-proxy": types.ServiceConditionStarted}), services["task"].DependsOn)
			if tc.app == nil {
				assert.Empty(t, services["app"].DependsOn)
			} else {
				assert.Equal(t, requiredDependencies(tc.app), services["app"].DependsOn)
			}
		})
	}

	t.Run("CronJob", func(t *testing.T) {
		r := convertManifest(t, cronJobManifest("nightly", "schedule: '@daily'", "", `restartPolicy: Never
initContainers:
- {name: proxy, image: busybox, restartPolicy: Always, startupProbe: {exec: {command: [ready]}}}
`+mainContainer))
		assert.Equal(t, []string{socketNotice("nightly")}, warningStrings(r.Warnings))
		proxy, task := r.Project.Services["nightly-init-proxy"], r.Project.Services["nightly"]
		assert.Equal(t, "no", proxy.Restart)
		assert.Nil(t, proxy.HealthCheck)
		assert.Nil(t, proxy.Deploy)
		assert.Empty(t, proxy.DependsOn)
		assert.Nil(t, task.Deploy)
		assert.Equal(t, requiredDependencies(map[string]string{"nightly-init-proxy": conditionCompleted}), task.DependsOn)
	})
}
