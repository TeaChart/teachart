// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
)

// initNames marks native sidecars with a leading "+".
func initNames(t *testing.T, pod core.PodSpec) []string {
	t.Helper()
	var names []string
	for _, c := range pod.InitContainers {
		name := c.Name
		if c.RestartPolicy != nil {
			require.Equal(t, core.ContainerRestartPolicyAlways, *c.RestartPolicy)
			name = "+" + name
		}
		names = append(names, name)
	}
	return names
}

func warningsWith(r *Result, text string) []string {
	var messages []string
	for _, w := range r.Warnings {
		if strings.Contains(w.Message, text) {
			messages = append(messages, w.Message)
		}
	}
	return messages
}

func TestRoundTripNativeSidecar(t *testing.T) {
	r, err := Convert(produce(t, `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 2
  template:
    spec:
      initContainers:
        - {name: prepare, image: busybox}
        - {name: proxy, image: envoy, restartPolicy: Always}
        - {name: migrate, image: app}
      containers: [{name: web, image: nginx}]
`), "")
	require.NoError(t, err)
	for _, w := range r.Warnings {
		require.NotEqual(t, convert.WarningSkip, w.Kind, w.Message)
	}
	require.Empty(t, warningsWith(r, "multiple times"))
	docs := render(t, r)
	require.Equal(t, []string{"Deployment/web"}, slices.Collect(maps.Keys(docs)))
	spec := decode[apps.Deployment](t, docs, "Deployment/web").Spec
	require.EqualValues(t, 2, *spec.Replicas)
	require.Equal(t, []string{"web-init-prepare", "+web-init-proxy", "web-init-migrate"}, initNames(t, spec.Template.Spec))
	require.Len(t, spec.Template.Spec.Containers, 1)
}

func TestRoundTripNativeSidecarProbes(t *testing.T) {
	for name, sidecar := range map[string]string{
		"all probes": `
          ports: [{name: proxy, containerPort: 8080}, {containerPort: 9090, protocol: UDP}]
          startupProbe: {httpGet: {path: /ready, port: proxy}, periodSeconds: 2, failureThreshold: 30}
          livenessProbe: {tcpSocket: {port: proxy}, timeoutSeconds: 3}
          readinessProbe: {exec: {command: [check, ready]}}`,
		"exec startup probe": `
          startupProbe: {exec: {command: [test, -f, /tmp/ready]}, initialDelaySeconds: 1, periodSeconds: 1, failureThreshold: 30}`,
	} {
		t.Run(name, func(t *testing.T) {
			manifest := `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      initContainers:
        - name: proxy
          image: envoy
          restartPolicy: Always` + sidecar + `
      containers: [{name: web, image: nginx}]
`
			want := decode[apps.Deployment](t, map[string]string{"web": manifest}, "web").Spec.Template.Spec.InitContainers[0]
			r, err := Convert(produce(t, manifest), "")
			require.NoError(t, err)
			for _, w := range r.Warnings {
				require.NotEqual(t, convert.WarningSkip, w.Kind, w.Message)
			}
			docs := render(t, r)
			require.Len(t, docs, 1)
			pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
			require.Equal(t, []string{"+web-init-proxy"}, initNames(t, pod))
			got := pod.InitContainers[0]
			require.Equal(t, want.Ports, got.Ports)
			require.Equal(t, want.StartupProbe, got.StartupProbe)
			require.Equal(t, want.LivenessProbe, got.LivenessProbe)
			require.Equal(t, want.ReadinessProbe, got.ReadinessProbe)
		})
	}
}

func TestRoundTripNativeSidecarStatefulSet(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: 2
  serviceName: db
  template:
    spec:
      initContainers:
        - {name: prepare, image: busybox}
        - {name: proxy, image: envoy, restartPolicy: Always}
      containers: [{name: db, image: postgres}]
`)
	require.Contains(t, p.Services["db-1-init-proxy"].DependsOn, "db-0")
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Equal(t, []string{"db-1-init-prepare: skipped depends_on db-0, Kubernetes does not guarantee startup order"}, warningsWith(r, "depends_on"))
	require.Empty(t, warningsWith(r, "multiple times"))
	docs := render(t, r)
	require.Equal(t, []string{"StatefulSet/db"}, slices.Collect(maps.Keys(docs)))
	spec := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec
	require.EqualValues(t, 2, *spec.Replicas)
	require.Equal(t, []string{"db-0-init-prepare", "+db-0-init-proxy"}, initNames(t, spec.Template.Spec))
	require.Len(t, spec.Template.Spec.Containers, 1)
}

func composeService(restart string, container object, dependencies ...string) types.ServiceConfig {
	svc := types.ServiceConfig{Image: "app", Restart: restart, DependsOn: types.DependsOnConfig{}}
	if container != nil {
		svc.Extensions = types.Extensions{xkube.Key: object{"container": container}}
	}
	for _, name := range dependencies {
		svc.DependsOn[name] = types.ServiceDependency{Condition: types.ServiceConditionStarted, Required: true}
	}
	return svc
}

func TestUnmarkedServiceStaysSeparate(t *testing.T) {
	r, err := Convert(&types.Project{Name: "demo", Services: types.Services{
		"web":   composeService("always", nil, "proxy"),
		"proxy": composeService("always", nil),
	}}, "")
	require.NoError(t, err)
	require.Equal(t, []string{"web: skipped depends_on proxy, Kubernetes does not guarantee startup order"}, warningsWith(r, "depends_on"))
	docs := render(t, r)
	require.Len(t, docs, 2)
	for _, name := range []string{"web", "proxy"} {
		pod := decode[apps.Deployment](t, docs, "Deployment/"+name).Spec.Template.Spec
		require.Empty(t, pod.InitContainers)
		require.Len(t, pod.Containers, 1)
	}
}

func TestNativeSidecarDependencies(t *testing.T) {
	sidecar := object{"sidecar": true}
	for _, tc := range []struct {
		name     string
		services types.Services
		inits    map[string][]string
		jobs     []string
		skipped  []string
	}{
		{
			name: "through other init containers",
			services: types.Services{
				"web":     composeService("always", nil, "migrate"),
				"migrate": composeService("no", nil, "proxy"),
				"proxy":   composeService("always", sidecar, "logger"),
				"logger":  composeService("always", sidecar, "setup"),
				"setup":   composeService("no", nil),
			},
			inits: map[string][]string{"web": {"setup", "+logger", "+proxy", "migrate"}},
		},
		{
			name: "only used by a job",
			services: types.Services{
				"task":  composeService("no", nil, "proxy"),
				"proxy": composeService("always", sidecar),
			},
			inits:   map[string][]string{"proxy": nil},
			jobs:    []string{"task"},
			skipped: []string{"task: skipped depends_on proxy, Kubernetes does not guarantee startup order"},
		},
		{
			name: "used by a job and a service",
			services: types.Services{
				"task":  composeService("no", nil, "proxy"),
				"web":   composeService("always", nil, "proxy"),
				"proxy": composeService("always", sidecar),
			},
			inits:   map[string][]string{"web": {"+proxy"}},
			jobs:    []string{"task"},
			skipped: []string{"task: skipped depends_on proxy, Kubernetes does not guarantee startup order"},
		},
		{
			name: "only marked services",
			services: types.Services{
				"a":     composeService("always", sidecar, "setup"),
				"b":     composeService("always", sidecar, "a"),
				"c":     composeService("always", sidecar, "b"),
				"setup": composeService("no", nil),
			},
			inits: map[string][]string{"c": {"setup", "+a", "+b"}},
		},
		{
			name: "same pod as the main service",
			services: types.Services{
				"web":   composeService("always", object{"pod": "web", "index": 1}, "proxy"),
				"proxy": composeService("always", object{"pod": "web", "index": 0, "sidecar": true}),
			},
			inits: map[string][]string{"web": {"+proxy"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Convert(&types.Project{Name: "demo", Services: tc.services}, "")
			require.NoError(t, err)
			require.Equal(t, tc.skipped, warningsWith(r, "depends_on"))
			require.Empty(t, warningsWith(r, "multiple times"))
			docs := render(t, r)
			require.Len(t, docs, len(tc.inits)+len(tc.jobs))
			for _, name := range tc.jobs {
				require.Contains(t, docs, "Job/"+name)
			}
			for name, want := range tc.inits {
				pod := decode[apps.Deployment](t, docs, "Deployment/"+name).Spec.Template.Spec
				require.Equal(t, want, initNames(t, pod))
				require.Len(t, pod.Containers, 1)
				require.Nil(t, pod.Containers[0].RestartPolicy)
			}
		})
	}
}

func TestNativeSidecarPorts(t *testing.T) {
	exposed := composeService("always", object{"sidecar": true})
	exposed.Expose = types.StringOrNumberList{"9090"}
	p := &types.Project{Name: "demo", Services: types.Services{
		"web":     composeService("always", nil, "metrics", "proxy"),
		"metrics": exposed,
		"proxy":   composeService("always", object{"sidecar": true, "ports": []object{{"name": "proxy", "containerPort": 8080}}}),
	}, Extensions: types.Extensions{xkube.Key: object{"services": []object{
		{"name": "web", "selector": []string{"web"}, "ports": []object{{"port": 80, "targetPort": "proxy"}}},
	}}}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Empty(t, warningsWith(r, "skipped"))
	docs := render(t, r)
	require.ElementsMatch(t, []string{"Deployment/web", "Service/web"}, slices.Collect(maps.Keys(docs)))
	pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
	require.Equal(t, []string{"+metrics", "+proxy"}, initNames(t, pod))
	require.Equal(t, []core.ContainerPort{{ContainerPort: 9090, Protocol: core.ProtocolTCP}}, pod.InitContainers[0].Ports)
	require.Equal(t, []core.ContainerPort{{Name: "proxy", ContainerPort: 8080}}, pod.InitContainers[1].Ports)
	require.Empty(t, pod.Containers[0].Ports)
}
