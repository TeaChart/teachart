// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	networking "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/yaml"
)

func produce(t *testing.T, manifest string) *types.Project {
	t.Helper()
	return produceWith(t, manifest, !convert.SymlinksSupported(t.TempDir()))
}

func produceWith(t *testing.T, manifest string, noSymlinks bool) *types.Project {
	t.Helper()
	return produceOptions(t, manifest, convert.Options{NoSymlinks: noSymlinks})
}

func produceOptions(t *testing.T, manifest string, options convert.Options) *types.Project {
	t.Helper()
	options.ProjectName, options.Namespace = "demo", "compose-ns"
	r, err := convert.Convert([]convert.Input{{Name: "input.yaml", Content: manifest}}, options)
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, r.Write(dir))
	opts, err := cli.NewProjectOptions([]string{filepath.Join(dir, "compose.yaml")})
	require.NoError(t, err)
	p, err := opts.LoadProject(t.Context())
	require.NoError(t, err)
	return p
}

func produceFixture(t *testing.T, name string) *types.Project {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return produce(t, string(data))
}

func TestRoundTripEmptyDirAliases(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      containers:
        - name: web
          image: nginx
          volumeMounts:
            - {name: work, mountPath: /work}
            - {name: work, mountPath: /alias, readOnly: true}
      volumes: [{name: work, emptyDir: {}}]
`)
	mounts := p.Services["web"].Volumes
	require.Len(t, mounts, 2)
	require.NotEmpty(t, mounts[0].Source)
	require.Equal(t, mounts[0].Source, mounts[1].Source)
	require.Len(t, p.Volumes, 1)
	require.Equal(t, map[string]any{"emptyDir": true}, p.Volumes[mounts[0].Source].Extensions["x-kubernetes"])
	r, err := Convert(p, "")
	require.NoError(t, err)
	pod := decode[apps.Deployment](t, render(t, r), "Deployment/web").Spec.Template.Spec
	require.Len(t, pod.Volumes, 1)
	require.NotNil(t, pod.Volumes[0].EmptyDir)
	require.ElementsMatch(t, []core.VolumeMount{
		{Name: pod.Volumes[0].Name, MountPath: "/work"},
		{Name: pod.Volumes[0].Name, MountPath: "/alias", ReadOnly: true},
	}, pod.Containers[0].VolumeMounts)
}

func TestRoundTripEmptyDirPermissions(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: Deployment
metadata: {name: grafana}
spec:
  template:
    spec:
      securityContext: {runAsUser: 472, fsGroup: 472}
      containers:
        - name: grafana
          image: grafana/grafana
          volumeMounts:
            - {name: search, mountPath: /var/lib/grafana-search}
            - {name: data, mountPath: /var/lib/grafana}
        - name: indexer
          image: example/indexer
          volumeMounts: [{name: search, mountPath: /index, readOnly: true}]
      volumes:
        - {name: search, emptyDir: {}}
        - {name: data, persistentVolumeClaim: {claimName: data}}
`)
	const helper = "grafana-grafana-volume-permissions"
	require.Contains(t, p.Services, helper)
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Contains(t, p.Services["grafana-grafana"].DependsOn, helper)
	for _, w := range r.Warnings {
		require.NotContains(t, w.Message, helper)
	}
	for file, content := range r.Files {
		require.NotContains(t, file+content, helper)
	}
	docs := render(t, r)
	require.Len(t, docs, 2)
	require.Contains(t, docs, "PersistentVolumeClaim/data")
	pod := decode[apps.Deployment](t, docs, "Deployment/grafana-grafana").Spec.Template.Spec
	require.Empty(t, pod.InitContainers)
	require.Len(t, pod.Containers, 2)
	require.Len(t, pod.Volumes, 2)
	index := pod.Containers[1].VolumeMounts[0]
	require.True(t, index.ReadOnly)
	for _, v := range pod.Volumes {
		if v.Name == index.Name {
			require.NotNil(t, v.EmptyDir)
		} else {
			require.NotNil(t, v.PersistentVolumeClaim)
		}
	}
	require.Contains(t, pod.Containers[0].VolumeMounts, core.VolumeMount{Name: index.Name, MountPath: "/var/lib/grafana-search"})
}

func TestRoundTripStartupOrder(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: 2
  podManagementPolicy: Parallel
  serviceName: db
  template:
    spec:
      containers: [{name: db, image: postgres, livenessProbe: {exec: {command: [pg_isready]}}}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: app}
spec:
  template:
    spec:
      initContainers: [{name: migrate, image: app}, {name: configure, image: app}]
      containers: [{name: app, image: app}]
---
apiVersion: batch/v1
kind: Job
metadata: {name: seed}
spec:
  template:
    spec:
      restartPolicy: Never
      initContainers: [{name: fetch, image: app}]
      containers: [{name: seed, image: app}]
`)
	for _, name := range []string{"app-init-migrate", "seed-init-fetch"} {
		require.Contains(t, p.Services[name].DependsOn, "db-0")
		require.Contains(t, p.Services[name].DependsOn, "db-1")
	}
	r, err := Convert(p, "")
	require.NoError(t, err)
	for _, w := range r.Warnings {
		require.NotContains(t, w.Message, "depends_on")
	}
	docs := render(t, r)
	inits := func(pod core.PodSpec) []string {
		var names []string
		for _, c := range pod.InitContainers {
			names = append(names, c.Name)
		}
		return names
	}
	require.Equal(t, []string{"app-init-migrate", "app-init-configure"}, inits(decode[apps.Deployment](t, docs, "Deployment/app").Spec.Template.Spec))
	require.Empty(t, decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec.Template.Spec.InitContainers)
	for key := range docs {
		require.NotContains(t, key, "Deployment/db")
	}
}

func TestRoundTripGroupedSelectors(t *testing.T) {
	p := produceFixture(t, "grouped.yaml")
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r, "services.frontend-web.replicas=3", "services.frontend-audit.replicas=9",
		"services.frontend-metrics.image.tag=2", "services.frontend-audit.env.LOG=debug", "services.frontend-metrics.resources.limits.cpu=50m")
	front := decode[apps.Deployment](t, docs, "Deployment/frontend-web").Spec
	back := decode[apps.Deployment](t, docs, "Deployment/backend").Spec
	require.NotContains(t, docs, "Deployment/frontend-metrics")
	require.NotContains(t, docs, "Deployment/frontend-audit")
	require.EqualValues(t, 3, *front.Replicas)
	require.Len(t, front.Template.Spec.InitContainers, 1)
	containers := front.Template.Spec.Containers
	require.Len(t, containers, 3)
	require.Equal(t, "nginx:1", containers[0].Image)
	require.Empty(t, containers[0].Ports)
	require.Equal(t, "exporter:2", containers[1].Image)
	require.Equal(t, "50m", containers[1].Resources.Limits.Cpu().String())
	require.EqualValues(t, 9090, containers[1].Ports[0].ContainerPort)
	require.Equal(t, "logger:1", containers[2].Image)
	require.Equal(t, []core.EnvVar{{Name: "LOG", Value: "debug"}}, containers[2].Env)
	shared := decode[core.Service](t, docs, "Service/shared").Spec
	selector := labels.SelectorFromSet(shared.Selector)
	require.True(t, selector.Matches(labels.Set(front.Template.Labels)))
	require.True(t, selector.Matches(labels.Set(back.Template.Labels)))
	frontend := decode[core.Service](t, docs, "Service/frontend").Spec
	selector = labels.SelectorFromSet(frontend.Selector)
	require.True(t, selector.Matches(labels.Set(front.Template.Labels)))
	require.False(t, selector.Matches(labels.Set(back.Template.Labels)))
	require.Len(t, frontend.Ports, 2)
	require.EqualValues(t, 8080, frontend.Ports[0].TargetPort.IntVal)
	require.EqualValues(t, 9090, frontend.Ports[1].TargetPort.IntVal)
}

func TestWorkloadGrouping(t *testing.T) {
	const api = `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  template:
    spec:
      containers: [{name: server, image: nginx}, {name: sidecar, image: busybox}]
`
	set := func(ns, name string, replicas int) string {
		return fmt.Sprintf(`apiVersion: apps/v1
kind: StatefulSet
metadata: {name: %s, namespace: %s}
spec:
  replicas: %d
  serviceName: peers
  template:
    spec:
      containers: [{name: server, image: %s}]
`, name, ns, replicas, name)
	}
	ha := set("demo", "postgresql", 3) + "---\n" + set("demo", "cache", 6)
	member := func(pod, name string, ordinal, index int) types.ServiceConfig {
		ext := object{}
		if name != "" {
			ext["statefulSet"] = object{"name": name, "ordinal": ordinal, "replicas": 1, "serviceName": "peers"}
		}
		if pod != "" {
			ext["container"] = object{"pod": pod, "index": index}
		}
		return types.ServiceConfig{Image: fmt.Sprintf("image-%d", index), Extensions: types.Extensions{xkube.Key: ext}}
	}
	const id = "blue/StatefulSet/db"
	pair := func(primary, sidecar string, ordinal int) types.Services {
		return types.Services{"server": member(id, primary, 0, 0), "agent": member(id, sidecar, ordinal, 1)}
	}
	conflict := pair("db", "db", 0)
	conflict["agent"].Extensions[xkube.Key].(object)["statefulSet"].(object)["serviceName"] = "other-peers"
	inherited := pair("db", "", 0)
	agent := inherited["agent"]
	agent.Restart = "no"
	inherited["agent"] = agent
	migrate, seed := member("setup", "", 0, 1), member("setup", "", 0, 0)
	migrate.Restart, seed.Restart = "no", "no"
	seed.DependsOn = types.DependsOnConfig{"migrate": {Required: true}}
	web := member("", "", 0, 0)
	web.DependsOn = types.DependsOnConfig{"migrate": {Required: true}, "seed": {Required: true}}
	type shape struct{ replicas, containers int }
	type workloads map[string]shape
	for _, tc := range []struct {
		name      string
		manifest  string
		services  types.Services
		pods      []string
		remove    string
		want      workloads
		initNames []string
		jobs      []string
		errors    []string
	}{
		{name: "same name different kinds", manifest: api + "---\n" + strings.Replace(api, "Deployment", "DaemonSet", 1),
			want: workloads{"Deployment/api-server": {1, 2}, "Deployment/api-daemonset-server": {1, 2}}},
		{name: "expanded namespace collision", manifest: set("blue", "pg", 3) + "---\n" + set("green", "pg", 3),
			errors: []string{"blue/StatefulSet/pg/", "green/StatefulSet/pg/", "both map to pg"}},
		{name: "single namespace collision", manifest: set("blue", "db", 1) + "---\n" + set("green", "db", 1),
			errors: []string{id, "green/StatefulSet/db", "both map to db"}},
		{name: "zero and single namespace collision", manifest: set("blue", "db", 0) + "---\n" + set("green", "db", 1),
			errors: []string{id, "green/StatefulSet/db", "both map to db"}},
		{name: "missing", pods: []string{id + "/0", ""}},
		{name: "missing first", pods: []string{"", id + "/1"}},
		{name: "opaque", pods: []string{"replica-a", "replica-b"}},
		{name: "shared opaque", pods: []string{"legacy", "legacy"}},
		{name: "mixed formats", pods: []string{id + "/0", "StatefulSet/db/1", "green/Deployment/db/2", "green/StatefulSet/other/3", "green/StatefulSet/db/99"}},
		{name: "conflicting sources after missing", pods: []string{"", id + "/1", "green/StatefulSet/db/2"}, errors: []string{id, "green/StatefulSet/db"}},
		{name: "sidecar inherits", services: pair("db", "", 0), want: workloads{"StatefulSet/db": {1, 2}}},
		{name: "primary inherits", services: pair("", "db", 0), want: workloads{"StatefulSet/db": {1, 2}}},
		{name: "inherit before restart check", services: inherited, want: workloads{"StatefulSet/db": {1, 2}}},
		{name: "shared pod init order", services: types.Services{"migrate": migrate, "seed": seed, "web": web},
			want: workloads{"Deployment/web": {1, 1}}, initNames: []string{"migrate", "seed"}},
		{name: "shared pod standalone jobs", services: types.Services{"migrate": migrate, "seed": seed}, jobs: []string{"migrate", "seed"}},
		{name: "conflicting service names", services: conflict, errors: []string{"server", "agent", "serviceName"}},
		{name: "conflicting names", services: pair("db", "other", 0), errors: []string{"server", "agent", "conflicting"}},
		{name: "conflicting ordinals", services: pair("db", "db", 1), errors: []string{"server", "agent", "conflicting"}},
		{name: "HA", manifest: ha, want: workloads{"StatefulSet/postgresql": {3, 1}, "StatefulSet/cache": {6, 1}}},
		{name: "deleted ordinal", manifest: ha, remove: "postgresql-2", want: workloads{"StatefulSet/postgresql": {2, 1}, "StatefulSet/cache": {6, 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &types.Project{Name: "demo", Services: tc.services}
			if tc.manifest != "" {
				p = produce(t, tc.manifest)
			}
			if tc.pods != nil {
				p.Services = types.Services{}
				for i, pod := range tc.pods {
					p.Services[fmt.Sprintf("db-%d", i)] = member(pod, "db", i, 0)
				}
				tc.want = workloads{"StatefulSet/db": {len(tc.pods), 1}}
			}
			if tc.remove != "" {
				require.Contains(t, p.Services, tc.remove)
				delete(p.Services, tc.remove)
			}
			r, err := Convert(p, "")
			if len(tc.errors) > 0 {
				require.Nil(t, r)
				for _, message := range tc.errors {
					require.ErrorContains(t, err, message)
				}
				return
			}
			require.NoError(t, err)
			if tc.remove != "" {
				require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningNotice, Message: "StatefulSet postgresql: ignored missing replicas starting at postgresql-2"})
			}
			docs := render(t, r)
			require.Len(t, docs, len(tc.want)+len(tc.jobs))
			for _, name := range tc.jobs {
				containers := decode[batch.Job](t, docs, "Job/"+name).Spec.Template.Spec.Containers
				require.Len(t, containers, 1)
				require.Equal(t, name, containers[0].Name)
			}
			for key, want := range tc.want {
				var replicas *int32
				var pod core.PodTemplateSpec
				if strings.HasPrefix(key, "Deployment/") {
					spec := decode[apps.Deployment](t, docs, key).Spec
					replicas, pod = spec.Replicas, spec.Template
				} else {
					spec := decode[apps.StatefulSet](t, docs, key).Spec
					replicas, pod = spec.Replicas, spec.Template
				}
				require.EqualValues(t, want.replicas, *replicas, key)
				require.Len(t, pod.Spec.Containers, want.containers, key)
				var initNames []string
				for _, c := range pod.Spec.InitContainers {
					initNames = append(initNames, c.Name)
				}
				require.Equal(t, tc.initNames, initNames)
				if tc.services != nil {
					for i, c := range pod.Spec.Containers {
						require.Equal(t, fmt.Sprintf("image-%d", i), c.Image)
					}
				}
			}
		})
	}
}

func TestRoundTripGroupedReplicas(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: 2
  serviceName: peers
  template:
    metadata: {labels: {app: db}}
    spec:
      containers:
        - {name: server, image: db:1}
        - {name: agent, image: agent:2}
`)
	p.Extensions = types.Extensions{xkube.Key: object{"services": []object{
		{"name": "peers", "selector": []string{"db-1-agent"}, "ports": []object{{"port": 80}}},
	}}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r)
	sts := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec
	require.EqualValues(t, 2, *sts.Replicas)
	containers := sts.Template.Spec.Containers
	require.Len(t, containers, 2)
	require.Equal(t, "db:1", containers[0].Image)
	require.Equal(t, "agent:2", containers[1].Image)
	s := decode[core.Service](t, docs, "Service/peers")
	require.True(t, labels.SelectorFromSet(s.Spec.Selector).Matches(labels.Set(sts.Template.Labels)))
}

func TestRoundTripInheritedLiterals(t *testing.T) {
	r, err := Convert(produceFixture(t, "inherited.yaml"), "")
	require.NoError(t, err)
	var previous []byte
	for _, override := range []bool{false, true} {
		var args []string
		text, shadow := "$(HOST)", "$(TEXT)-new"
		if override {
			args = []string{"services.literals-inherited.env.TEXT=$(NEW)", "services.literals-shadow.env.TEXT=$(NEW)"}
			text, shadow = "$(NEW)", "$$(NEW)"
		}
		docs := render(t, r, args...)
		containers := decode[apps.Deployment](t, docs, "Deployment/literals-inherited").Spec.Template.Spec.Containers
		require.Len(t, containers, 3)
		require.Empty(t, containers[0].Env)
		require.Len(t, containers[0].EnvFrom, 1)
		name := containers[0].EnvFrom[0].SecretRef.Name
		require.Regexp(t, `-inherited-env-[a-f0-9]{12}$`, name)
		secret := decode[core.Secret](t, docs, "Secret/"+name)
		require.Equal(t, map[string]string{"TEXT": text, "COST": "$$5", "HOST": "local"}, secret.StringData)
		require.Equal(t, []core.EnvVar{
			{Name: "A", Value: "$$(HOST)"}, {Name: "B", Value: "$$(TEXT) $$$$5"},
			{Name: "COPY", Value: "$(A)-$(B)"}, {Name: "A", Value: "final"}, {Name: "B", Value: "final"}, {Name: "C", Value: "$$$$5"},
		}, containers[1].Env)
		require.Equal(t, []core.EnvVar{{Name: "OLD", Value: "$(TEXT)"}, {Name: "TEXT", Value: shadow}}, containers[2].Env)
		original := decode[core.Secret](t, docs, "Secret/"+containers[2].EnvFrom[0].SecretRef.Name)
		require.Equal(t, "$(HOST)", original.StringData["TEXT"])
		current, err := json.Marshal(containers[2])
		require.NoError(t, err)
		if override {
			meta, err := strategicpatch.NewPatchMetaFromStruct(core.Container{})
			require.NoError(t, err)
			patch, err := strategicpatch.CreateThreeWayMergePatch(previous, current, previous, meta, true)
			require.NoError(t, err)
			updated, err := strategicpatch.StrategicMergePatch(previous, patch, core.Container{})
			require.NoError(t, err)
			require.JSONEq(t, string(current), string(updated))
		}
		previous = current
	}
}

func TestInheritedRollout(t *testing.T) {
	r := fixture(t, "inherited-rollout.yaml")
	docs := render(t, r)
	pod := func(docs map[string]string, name string) core.PodTemplateSpec {
		t.Helper()
		return decode[apps.Deployment](t, docs, "Deployment/"+name).Spec.Template
	}
	first, second := pod(docs, "app-app"), pod(docs, "app-app-app")
	require.Len(t, first.Spec.Containers, 2)
	require.Len(t, first.Spec.InitContainers, 1)
	require.Len(t, second.Spec.InitContainers, 1)
	require.Equal(t, first.Spec.InitContainers, second.Spec.InitContainers)
	seen := map[string]bool{}
	for _, c := range []core.Container{first.Spec.Containers[0], first.Spec.Containers[1], second.Spec.Containers[0], first.Spec.InitContainers[0]} {
		require.Len(t, c.EnvFrom, 1)
		name := c.EnvFrom[0].SecretRef.Name
		require.NotContains(t, seen, name)
		seen[name] = true
		require.LessOrEqual(t, len(name), 63)
		require.Regexp(t, `^[a-z][a-z0-9-]*[a-z0-9]$`, name)
		require.Equal(t, c.Image, decode[core.Secret](t, docs, "Secret/"+name).StringData["SETTING"])
	}
	const key = "checksum/inherited-env"
	require.NotContains(t, pod(docs, "separate").Annotations, key)
	for _, service := range []string{"app-app", "app-app-app-app", "app-app-app", "prepare", "separate"} {
		changed := render(t, r, "services."+service+".env.SETTING=changed")
		for _, name := range []string{"app-app", "app-app-app"} {
			before, after := pod(docs, name), pod(changed, name)
			require.Regexp(t, `^[a-f0-9]{64}$`, before.Annotations[key])
			require.Equal(t, before.Spec, after.Spec)
			consumes := service == name || service == "prepare" || service == "app-app-app-app" && name == "app-app"
			require.Equal(t, consumes, before.Annotations[key] != after.Annotations[key], "%s changing %s", name, service)
		}
	}
}

func TestInheritedJobTemplateIsImmutable(t *testing.T) {
	r := fixture(t, "inherited-rollout.yaml")
	before := render(t, r)
	after := render(t, r, "services.migrate.env.SETTING=new", "services.db-0.env.SETTING=new")
	job := decode[batch.Job](t, before, "Job/migrate").Spec.Template
	require.NotContains(t, job.Annotations, "checksum/inherited-env")
	require.Equal(t, job, decode[batch.Job](t, after, "Job/migrate").Spec.Template)
	secret := job.Spec.Containers[0].EnvFrom[0].SecretRef.Name
	require.Equal(t, "new", decode[core.Secret](t, after, "Secret/"+secret).StringData["SETTING"])
	checksum := func(docs map[string]string) string {
		return decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec.Template.Annotations["checksum/inherited-env"]
	}
	require.NotEmpty(t, checksum(before))
	require.NotEqual(t, checksum(before), checksum(after))
}

func TestResourceAPIGroups(t *testing.T) {
	gateway := func(version string) object {
		return object{"apiVersion": version, "kind": "Gateway", "metadata": object{"name": "web"}}
	}
	manifests := []object{gateway("gateway.networking.k8s.io/v1"), gateway("networking.istio.io/v1")}
	p := &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: object{"manifests": manifests}}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := renderDocuments(t, r, true)
	require.Contains(t, docs, "gateway.networking.k8s.io/Gateway/web")
	require.Contains(t, docs, "networking.istio.io/Gateway/web")
	manifests[1] = gateway("gateway.networking.k8s.io/v1beta1")
	r, err = Convert(p, "")
	require.Nil(t, r)
	require.ErrorContains(t, err, "duplicate generated resource gateway.networking.k8s.io/Gateway/web")
}

func TestDuplicateChartEntries(t *testing.T) {
	b := builder{Result: Result{Files: map[string]string{}}}
	b.addFile("templates/example.yaml", "first")
	b.addFile("templates/example.yaml", "second")
	require.ErrorContains(t, b.err, "duplicate generated template templates/example.yaml")
	require.Equal(t, "first", b.Files["templates/example.yaml"])
	p := &types.Project{Name: "demo", Services: types.Services{"api": {Image: "app"}}}
	p.Extensions = types.Extensions{xkube.Key: object{"manifests": []object{
		{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": object{"name": "api"}},
	}}}
	r, err := Convert(p, "")
	require.Nil(t, r)
	require.ErrorContains(t, err, "duplicate generated resource apps/Deployment/api")
}

func TestComposeLiteralDollars(t *testing.T) {
	v := "$(HOST) $$5"
	p := &types.Project{Name: "demo", Services: types.Services{"app": {Image: "app", Environment: types.MappingWithEquals{"TEXT": &v}}}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r, "services.app.env.EXTRA=$(TEXT)")
	c := decode[apps.Deployment](t, docs, "Deployment/app").Spec.Template.Spec.Containers[0]
	require.Equal(t, []core.EnvVar{{Name: "EXTRA", Value: "$$(TEXT)"}, {Name: "TEXT", Value: "$$(HOST) $$$$5"}}, c.Env)
}

func legacyFixture(t *testing.T, name string) *types.Project {
	t.Helper()
	p := produceFixture(t, name)
	for _, svc := range p.Services {
		c := svc.Extensions[xkube.Key].(object)["container"].(object)
		delete(c, "pod")
		delete(c, "index")
	}
	return p
}

func TestRoundTripPortlessTargets(t *testing.T) {
	p := legacyFixture(t, "portless.yaml")
	for _, key := range []string{"multi-server", "multi-helper"} {
		w, err := xkube.DecodeService(key, p.Services[key].Extensions)
		require.NoError(t, err)
		require.Equal(t, key == "multi-server", w.Container.Primary)
		for _, port := range p.Services[key].Ports {
			require.NotEqualValues(t, 9090, port.Target)
			require.NotEqualValues(t, 9091, port.Target)
		}
	}
	r, err := Convert(p, "")
	require.NoError(t, err)
	for _, warning := range r.Warnings {
		require.NotContains(t, warning.Message, "no primary container recorded")
	}
	docs := render(t, r)
	for name, owner := range map[string]string{
		"implicit": "single", "explicit": "single", "published": "multi-server",
		"internal": "multi-server", "internal-default": "multi-server",
	} {
		svc := decode[core.Service](t, docs, "Service/"+name)
		selector := labels.SelectorFromSet(svc.Spec.Selector)
		for _, key := range []string{"single", "multi-server", "multi-helper"} {
			pod := decode[apps.Deployment](t, docs, "Deployment/"+key).Spec.Template
			require.Empty(t, pod.Spec.Containers[0].Ports)
			require.Equal(t, key == owner, selector.Matches(labels.Set(pod.Labels)), "Service %s selecting %s", name, key)
		}
	}
}

func TestDeclaredTargetTakesPrecedenceOverPrimary(t *testing.T) {
	p := legacyFixture(t, "portless.yaml")
	helper := p.Services["multi-helper"].Extensions[xkube.Key].(object)["container"].(object)
	helper["ports"] = []object{{"containerPort": 9090}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r)
	selector := labels.SelectorFromSet(decode[core.Service](t, docs, "Service/internal").Spec.Selector)
	for _, key := range []string{"multi-server", "multi-helper"} {
		pod := decode[apps.Deployment](t, docs, "Deployment/"+key).Spec.Template
		require.Equal(t, key == "multi-helper", selector.Matches(labels.Set(pod.Labels)))
	}
}

func TestPortlessSelectorWithoutContainerOrder(t *testing.T) {
	p := legacyFixture(t, "portless.yaml")
	for key, svc := range p.Services {
		delete(svc.Extensions[xkube.Key].(object)["container"].(object), "primary")
		svc.Ports = nil
		p.Services[key] = svc
	}
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningNotice, Message: "Service published: no primary container recorded for target port 80, using multi-helper"})
	primary := p.Services["multi-server"]
	primary.Networks["default"].Ipv4Address = "10.213.255.254"
	r, err = Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r)
	selector := labels.SelectorFromSet(decode[core.Service](t, docs, "Service/published").Spec.Selector)
	for _, key := range []string{"multi-server", "multi-helper"} {
		pod := decode[apps.Deployment](t, docs, "Deployment/"+key).Spec.Template
		require.Equal(t, key == "multi-server", selector.Matches(labels.Set(pod.Labels)))
	}
}

func TestRoundTripSidecarSelectors(t *testing.T) {
	p := legacyFixture(t, "sidecar.yaml")
	for _, declared := range []bool{false, true} {
		sidecar := p.Services["web-busybox"]
		ext := sidecar.Extensions[xkube.Key].(object)
		if declared {
			ext["container"] = object{"ports": []object{{"name": "metrics", "containerPort": 8080, "protocol": "UDP"}}}
		}
		r, err := Convert(p, "")
		require.NoError(t, err)
		docs := render(t, r)
		web := decode[apps.Deployment](t, docs, "Deployment/web-nginx").Spec.Template
		busy := decode[apps.Deployment](t, docs, "Deployment/web-busybox").Spec.Template
		if declared {
			require.Len(t, busy.Spec.Containers[0].Ports, 1)
		} else {
			require.Empty(t, busy.Spec.Containers[0].Ports)
		}
		for _, name := range []string{"named", "numeric"} {
			svc := decode[core.Service](t, docs, "Service/"+name)
			selector := labels.SelectorFromSet(svc.Spec.Selector)
			require.True(t, selector.Matches(labels.Set(web.Labels)), name)
			require.False(t, selector.Matches(labels.Set(busy.Labels)), name)
		}
	}
}

func TestRoundTripEnvFromAndOverrides(t *testing.T) {
	p := produceFixture(t, "sidecar.yaml")
	svc := p.Services["web-nginx"]
	extra := "extra"
	svc.Environment["ADDED"] = &extra
	environment := func(overrides ...string) []core.EnvVar {
		t.Helper()
		r, err := Convert(p, "")
		require.NoError(t, err)
		docs := render(t, r, overrides...)
		web := decode[apps.Deployment](t, docs, "Deployment/web-nginx")
		c := web.Spec.Template.Spec.Containers[0]
		require.Len(t, c.EnvFrom, 1)
		secret := decode[core.Secret](t, docs, "Secret/"+c.EnvFrom[0].SecretRef.Name)
		require.Equal(t, map[string]string{"REGION": "east"}, secret.StringData)
		env := c.Env
		names := []string{}
		for _, e := range env {
			names = append(names, e.Name)
		}
		require.Equal(t, []string{"POD_NAME", "ADDRESS", "NEXT", "ADDED"}, names)
		return env
	}
	env := environment()
	require.Equal(t, "metadata.name", env[0].ValueFrom.FieldRef.FieldPath)
	require.Equal(t, "$(REGION)-$(POD_NAME)", env[1].Value)
	resolved := map[string]string{"REGION": "east"}
	for _, e := range env {
		value := e.Value
		if e.ValueFrom != nil {
			value = "web-123"
		}
		for name, v := range resolved {
			value = strings.ReplaceAll(value, "$("+name+")", v)
		}
		resolved[e.Name] = value
	}
	require.Equal(t, "east-web-123.svc", resolved["NEXT"])
	env = environment("services.web-nginx.env.ADDRESS=$(REGION)")
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: "$$(REGION)"}, env[1])
	svc.Extensions[xkube.Key].(object)["environment"] = object{"POD_NAME": "fixed", "ADDRESS": "custom"}
	env = environment()
	require.Equal(t, core.EnvVar{Name: "POD_NAME", Value: "fixed"}, env[0])
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: "custom"}, env[1])
	env = environment("services.web-nginx.env.POD_NAME=override", "services.web-nginx.env.ADDRESS=")
	require.Equal(t, core.EnvVar{Name: "POD_NAME", Value: "override"}, env[0])
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: ""}, env[1])
}

func TestRoundTripEnvShadowing(t *testing.T) {
	data, err := os.ReadFile("testdata/env-order.yaml")
	require.NoError(t, err)
	for _, region := range []string{"west", "$(REGION)-west"} {
		t.Run(region, func(t *testing.T) {
			p := produce(t, strings.Replace(string(data), "value: west", "value: '"+region+"'", 1))
			app := p.Services["app"]
			literal := "added"
			app.Environment["ADDED"] = &literal
			check := func(finalRegion, finalVersion string, overrides ...string) {
				t.Helper()
				r, err := Convert(p, "")
				require.NoError(t, err)
				docs := render(t, r, overrides...)
				web := decode[apps.Deployment](t, docs, "Deployment/app")
				c := web.Spec.Template.Spec.Containers[0]
				require.Len(t, c.EnvFrom, 1)
				secret := decode[core.Secret](t, docs, "Secret/"+c.EnvFrom[0].SecretRef.Name)
				require.Equal(t, map[string]string{"HOST": "some-host", "REGION": "east", "TEXT": "$(HOST)", "COST": "$1 $$"}, secret.StringData)
				require.Equal(t, []core.EnvVar{
					{Name: "ADDRESS", Value: "$(REGION)"}, {Name: "REGION", Value: finalRegion},
					{Name: "VERSION", Value: "first"}, {Name: "COPY", Value: "$(VERSION)"},
					{Name: "VERSION", Value: finalVersion}, {Name: "AFTER", Value: "$(REGION)-$(VERSION)"},
					{Name: "ADDED", Value: "added"},
				}, c.Env)
			}
			check(region, "second")
			app.Extensions[xkube.Key].(object)["environment"] = object{"REGION": "extension", "VERSION": "new"}
			check("extension", "new")
			check("override", "latest", "services.app.env.REGION=override", "services.app.env.VERSION=latest")
		})
	}
}

func TestRoundTripIdentity(t *testing.T) {
	p := produceFixture(t, "ha.yaml")
	svc := p.Services["db-0"]
	require.Equal(t, "db-0.svc", *svc.Environment["ADDRESS"])
	require.Equal(t, "compose-ns", *svc.Environment["NS"])
	ip := *svc.Environment["IP"]
	require.NotEmpty(t, ip)
	region := "west"
	svc.Environment["REGION"] = &region
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.NotContains(t, r.Files["values.yaml"], ip)
	docs := render(t, r, "services.db-0.env.PLAIN=changed", "services.db-0.env.USER=override", "services.db-0.env.EXTRA=added")
	for _, literal := range []string{ip, "compose-ns", "db-0.svc"} {
		require.NotContains(t, docs["StatefulSet/db"], literal)
	}
	sts := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec
	require.EqualValues(t, 3, *sts.Replicas)
	c := sts.Template.Spec.Containers[0]
	require.Equal(t, []string{"start", "$(MY_POD_NAME)"}, c.Command)
	require.Equal(t, []string{"--host=$(ADDRESS)", "--ip=$(IP)"}, c.Args)
	names := []string{}
	for _, e := range c.Env {
		names = append(names, e.Name)
	}
	require.Equal(t, []string{"MY_POD_NAME", "NS", "IP", "ADDRESS", "REGION", "USER", "CPU", "PLAIN", "MEMORY", "EXTRA"}, names)
	require.Equal(t, 1, strings.Count(docs["StatefulSet/db"], "divisor:"))
	for i, field := range []string{"metadata.name", "metadata.namespace", "status.podIP"} {
		require.Equal(t, field, c.Env[i].ValueFrom.FieldRef.FieldPath)
	}
	require.Equal(t, "$(MY_POD_NAME).svc", c.Env[3].Value)
	require.Equal(t, core.EnvVar{Name: "REGION", Value: "west"}, c.Env[4])
	require.Equal(t, core.EnvVar{Name: "USER", Value: "override"}, c.Env[5])
	require.Equal(t, "limits.cpu", c.Env[6].ValueFrom.ResourceFieldRef.Resource)
	require.Equal(t, "1m", c.Env[6].ValueFrom.ResourceFieldRef.Divisor.String())
	require.Equal(t, "changed", c.Env[7].Value)
	require.Len(t, c.Ports, 2)
	ports := map[string]int32{}
	for _, port := range c.Ports {
		ports[port.Name] = port.ContainerPort
	}
	service := decode[core.Service](t, docs, "Service/peers")
	require.EqualValues(t, 5433, service.Spec.Ports[0].Port)
	require.EqualValues(t, 5432, ports[service.Spec.Ports[0].TargetPort.StrVal])
	require.EqualValues(t, 5432, ports[c.ReadinessProbe.TCPSocket.Port.StrVal])
	require.EqualValues(t, 9090, ports[c.LivenessProbe.HTTPGet.Port.StrVal])
}

func TestRoundTripUnmatchedService(t *testing.T) {
	p := produceFixture(t, "ha.yaml")
	ext := p.Extensions[xkube.Key].(map[string]any)
	for _, legacy := range []bool{false, true} {
		if legacy {
			services := ext["services"].([]any)
			ext["services"] = append(services, object{"name": "orphan", "selector": []string{}, "ports": []object{{"port": 80}}})
		}
		r, err := Convert(p, "")
		require.NoError(t, err)
		docs := render(t, r)
		orphan := decode[core.Service](t, docs, "Service/orphan")
		require.Equal(t, "original", orphan.Annotations["keep"])
		require.Equal(t, "missing", orphan.Spec.Selector["app"])
	}
}

func TestRoundTripFileModes(t *testing.T) {
	r, err := Convert(produceFixture(t, "ha.yaml"), "")
	require.NoError(t, err)
	docs := render(t, r)
	pod := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec.Template.Spec
	modes := map[string]int32{}
	for _, v := range pod.Volumes {
		if cfg := v.ConfigMap; cfg != nil {
			require.NotNil(t, cfg.DefaultMode)
			require.Equal(t, *cfg.DefaultMode, *cfg.Items[0].Mode)
			modes["config"] = *cfg.DefaultMode
			require.Equal(t, "east", decode[core.ConfigMap](t, docs, "ConfigMap/"+cfg.Name).Data[cfg.Items[0].Key])
		}
		if sec := v.Secret; sec != nil {
			require.NotNil(t, sec.DefaultMode)
			require.Equal(t, *sec.DefaultMode, *sec.Items[0].Mode)
			modes["secret"] = *sec.DefaultMode
			require.Equal(t, "example", string(decode[core.Secret](t, docs, "Secret/"+sec.SecretName).Data[sec.Items[0].Key]))
		}
	}
	require.Equal(t, map[string]int32{"config": 0011, "secret": 0}, modes)
}

func TestServiceTypeOverrides(t *testing.T) {
	r := fixture(t, "compose.yaml")
	for _, kind := range []string{"ClusterIP", "LoadBalancer", "NodePort"} {
		docs := render(t, r, "services.web.service.type="+kind)
		s := decode[core.Service](t, docs, "Service/web")
		require.EqualValues(t, kind, s.Spec.Type)
		if kind == "ClusterIP" {
			require.NotContains(t, docs["Service/web"], "nodePort:")
		} else {
			require.EqualValues(t, 30080, s.Spec.Ports[0].NodePort)
		}
	}
}

func TestClaimNamesAndStorageClass(t *testing.T) {
	var svc types.ServiceConfig
	svc.Image = "example/app"
	svc.Volumes = []types.ServiceVolumeConfig{
		{Type: "volume", Source: "custom-name", Target: "/template"},
		{Type: "volume", Source: "data", Target: "/external"},
		{Type: "volume", Source: "app-file-4", Target: "/cache"},
		{Type: "volume", Source: "fast", Target: "/fast"},
	}
	svc.Extensions = types.Extensions{xkube.Key: object{
		"files": object{"/extra": "extra"},
		"statefulSet": object{"name": "app", "serviceName": "app", "ordinal": 0, "replicas": 1,
			"volumes":              object{"data": "custom-name"},
			"volumeClaimTemplates": []object{{"metadata": object{"name": "data"}, "spec": object{"accessModes": []string{"ReadWriteOnce"}}}},
		},
	}}
	p := &types.Project{Name: "demo", Services: types.Services{"app": svc}, Volumes: types.Volumes{
		"custom-name": {}, "data": {},
		"app-file-4": {Extensions: types.Extensions{xkube.Key: object{"storageClassName": ""}}},
		"fast":       {Extensions: types.Extensions{xkube.Key: object{"storageClassName": "ssd"}}},
	}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r)
	require.NotContains(t, docs, "PersistentVolumeClaim/custom-name")
	require.Nil(t, decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/data").Spec.StorageClassName)
	empty := decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/app-file-4").Spec.StorageClassName
	require.NotNil(t, empty)
	require.Empty(t, *empty)
	require.Equal(t, "ssd", *decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/fast").Spec.StorageClassName)
	pod := decode[apps.StatefulSet](t, docs, "StatefulSet/app").Spec.Template.Spec
	volumes := map[string]core.Volume{"data": {}}
	for _, v := range pod.Volumes {
		require.NotContains(t, volumes, v.Name)
		volumes[v.Name] = v
	}
	mounts := map[string]string{}
	for _, m := range pod.Containers[0].VolumeMounts {
		mounts[m.MountPath] = m.Name
	}
	require.Equal(t, "data", mounts["/template"])
	require.Equal(t, "data", volumes[mounts["/external"]].PersistentVolumeClaim.ClaimName)
	require.Equal(t, "app-file-4", volumes[mounts["/cache"]].PersistentVolumeClaim.ClaimName)
	require.NotNil(t, volumes[mounts["/extra"]].ConfigMap)
}

func TestRoundTripZeroScale(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: StatefulSet
metadata: {name: idle}
spec:
  serviceName: idle
  replicas: 0
  template:
    spec:
      containers: [{name: app, image: example/app}]
`)
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Zero(t, *decode[apps.StatefulSet](t, render(t, r), "StatefulSet/idle").Spec.Replicas)
}

func TestRoundTripStatefulSetServiceName(t *testing.T) {
	for name, tc := range map[string]struct {
		field  string
		legacy bool
		want   string
	}{
		"omitted":      {},
		"legacy empty": {legacy: true},
		"valid":        {field: "serviceName: peers", want: "peers"},
	} {
		for _, replicas := range []int32{1, 3} {
			t.Run(fmt.Sprintf("%s with %d replicas", name, replicas), func(t *testing.T) {
				p := produce(t, fmt.Sprintf(`apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: %d
  %s
  template:
    spec:
      containers: [{name: db, image: postgres}]
`, replicas, tc.field))
				require.Len(t, p.Services, int(replicas))
				if tc.legacy {
					for _, svc := range p.Services {
						svc.Extensions[xkube.Key].(map[string]any)["statefulSet"].(map[string]any)["serviceName"] = ""
					}
				}
				r, err := Convert(p, "")
				require.NoError(t, err)
				docs := render(t, r)
				set := decode[apps.StatefulSet](t, docs, "StatefulSet/db")
				require.Equal(t, &replicas, set.Spec.Replicas)
				require.Equal(t, tc.want, set.Spec.ServiceName)
				if tc.want == "" {
					require.NotContains(t, docs["StatefulSet/db"], "serviceName")
				}
			})
		}
	}
}

func TestRoundTripFSGroup(t *testing.T) {
	p := produce(t, `apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: 2
  serviceName: peers
  template:
    spec:
      securityContext: {fsGroup: 1001, fsGroupChangePolicy: OnRootMismatch, supplementalGroups: [3000]}
      initContainers: [{name: prep, image: busybox, volumeMounts: [{name: work, mountPath: /prep, subPath: conf}]}]
      containers:
        - name: db
          image: postgres
          securityContext: {runAsUser: 1001}
          volumeMounts:
            - {name: data, mountPath: /data}
            - {name: work, mountPath: /conf, subPath: conf}
            - {name: work, mountPath: /tmp, subPath: tmp}
      volumes: [{name: work, emptyDir: {}}]
  volumeClaimTemplates: [{metadata: {name: data}, spec: {accessModes: [ReadWriteOnce]}}]
`)
	r, err := Convert(p, "")
	require.NoError(t, err)
	for _, w := range r.Warnings {
		require.NotRegexp(t, "group_add|nocopy|volume-permissions", w.Message)
	}
	pod := decode[apps.StatefulSet](t, render(t, r), "StatefulSet/db").Spec.Template.Spec
	policy := core.FSGroupChangeOnRootMismatch
	require.Equal(t, &core.PodSecurityContext{FSGroup: new(int64(1001)), FSGroupChangePolicy: &policy, SupplementalGroups: []int64{3000}}, pod.SecurityContext)
	require.Len(t, pod.Volumes, 2)
	names := map[string]string{}
	for _, m := range pod.Containers[0].VolumeMounts {
		require.Empty(t, m.SubPath)
		names[m.MountPath] = m.Name
	}
	require.Equal(t, "data", names["/data"])
	require.NotEqual(t, names["/conf"], names["/tmp"])
	require.Equal(t, names["/conf"], pod.InitContainers[0].VolumeMounts[0].Name)
}

func TestRoundTripReadOnlyRootFilesystem(t *testing.T) {
	r, err := Convert(produce(t, `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      initContainers:
        - {name: prep, image: busybox, securityContext: {readOnlyRootFilesystem: true}}
        - {name: seed, image: busybox}
      containers:
        - {name: web, image: nginx, securityContext: {readOnlyRootFilesystem: true}, livenessProbe: {httpGet: {port: 80}}}
        - {name: side, image: busybox}
`), "")
	require.NoError(t, err)
	pod := decode[apps.Deployment](t, render(t, r), "Deployment/web-web").Spec.Template.Spec
	require.Len(t, pod.InitContainers, 2)
	require.Len(t, pod.Containers, 2)
	for _, containers := range [][]core.Container{pod.InitContainers, pod.Containers} {
		require.Equal(t, &core.SecurityContext{ReadOnlyRootFilesystem: new(true)}, containers[0].SecurityContext)
		require.Nil(t, containers[1].SecurityContext)
	}
}

func TestGroupAddWithoutPodSecurityContext(t *testing.T) {
	r, err := Convert(&types.Project{Name: "demo", Services: types.Services{"web": {Image: "nginx", GroupAdd: []string{"1000", "docker"}}}}, "")
	require.NoError(t, err)
	for _, group := range []string{"1000", "docker"} {
		require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningSkip, Message: "web: skipped group_add " + group})
	}
}

func TestNetworkProbesAndClaimSubPathsRoundTrip(t *testing.T) {
	const manifest = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: shared}
spec: {accessModes: [ReadWriteMany], resources: {requests: {storage: 1Gi}}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      initContainers: [{name: prep, image: busybox, volumeMounts: [{name: files, mountPath: /prep, subPath: web/files}]}]
      containers:
        - name: web
          image: nginx
          ports: [{name: http, containerPort: 8080}]
          livenessProbe: {httpGet: {path: "/live?x=$HOME", port: http, scheme: HTTPS, httpHeaders: [{name: Host, value: a.test}]}, timeoutSeconds: 3}
          startupProbe: {httpGet: {path: /live, port: http}, failureThreshold: 30}
          volumeMounts:
            - {name: files, mountPath: /files, subPath: web/files}
            - {name: files, mountPath: /logs, subPath: logs, readOnly: true}
            - {name: files, mountPath: /all}
      volumes: [{name: files, persistentVolumeClaim: {claimName: shared}}]
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  replicas: %d
  serviceName: db
  template:
    spec:
      containers:
        - name: db
          image: redis
          livenessProbe: {tcpSocket: {port: 6379}, periodSeconds: 5}
          readinessProbe: {tcpSocket: {port: 6379}}
          volumeMounts: [{name: data, mountPath: /data, subPath: redis}]
  volumeClaimTemplates: [{metadata: {name: data}, spec: {accessModes: [ReadWriteOnce]}}]
`
	mounts := func(list []core.VolumeMount) []core.VolumeMount {
		list = slices.Clone(list)
		for i := range list {
			list[i].Name = ""
		}
		return list
	}
	for _, replicas := range []int{1, 2} {
		content := fmt.Sprintf(manifest, replicas)
		original := strings.Split(content, "\n---\n")
		docs := map[string]string{"web": original[1], "db": original[2]}
		wantPod := decode[apps.Deployment](t, docs, "web").Spec.Template.Spec
		wantWeb := wantPod.Containers[0]
		wantDB := decode[apps.StatefulSet](t, docs, "db").Spec.Template.Spec.Containers[0]

		r, err := Convert(produce(t, content), "")
		require.NoError(t, err)
		for _, w := range r.Warnings {
			if replicas > 1 && w.Kind == convert.WarningSkip {
				require.Regexp(t, "^db-[01]: skipped (hostname|networks)$", w.Message)
				continue
			}
			require.NotEqual(t, convert.WarningSkip, w.Kind, w.Message)
		}
		for file, content := range r.Files {
			require.NotContains(t, file+content, "teachart-probe")
			require.NotContains(t, file+content, "volume-permissions")
		}
		got := render(t, r)
		require.ElementsMatch(t, []string{"PersistentVolumeClaim/shared", "Deployment/web", "StatefulSet/db"}, slices.Collect(maps.Keys(got)))

		pod := decode[apps.Deployment](t, got, "Deployment/web").Spec.Template.Spec
		require.Len(t, pod.InitContainers, 1)
		require.Len(t, pod.Containers, 1)
		web := pod.Containers[0]
		require.Equal(t, wantWeb.LivenessProbe, web.LivenessProbe)
		require.Equal(t, wantWeb.StartupProbe, web.StartupProbe)
		require.Nil(t, web.ReadinessProbe)
		require.Len(t, pod.Volumes, 1)
		require.Equal(t, "shared", pod.Volumes[0].PersistentVolumeClaim.ClaimName)
		require.ElementsMatch(t, mounts(wantWeb.VolumeMounts), mounts(web.VolumeMounts))
		require.Equal(t, mounts(wantPod.InitContainers[0].VolumeMounts), mounts(pod.InitContainers[0].VolumeMounts))

		sts := decode[apps.StatefulSet](t, got, "StatefulSet/db").Spec
		require.EqualValues(t, replicas, *sts.Replicas)
		require.Len(t, sts.VolumeClaimTemplates, 1)
		require.Empty(t, sts.Template.Spec.Volumes)
		db := sts.Template.Spec.Containers[0]
		require.Equal(t, wantDB.LivenessProbe, db.LivenessProbe)
		require.Equal(t, wantDB.ReadinessProbe, db.ReadinessProbe)
		require.Equal(t, wantDB.VolumeMounts, db.VolumeMounts)
	}
}

func TestComposeOnlyHealthcheckWithoutProbe(t *testing.T) {
	p := produce(t, `apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  containers: [{name: web, image: nginx, livenessProbe: {tcpSocket: {port: 80}}}]
`)
	delete(p.Services["web"].Extensions[xkube.Key].(object), "livenessProbe")
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningSkip, Message: "web: skipped healthcheck, it works only in Compose and x-kubernetes has no livenessProbe"})
	c := decode[apps.Deployment](t, render(t, r), "Deployment/web").Spec.Template.Spec.Containers[0]
	require.Nil(t, c.LivenessProbe)
	require.Nil(t, c.ReadinessProbe)
}

// eachLayout runs test with linked directories and with the file by file fallback.
func eachLayout(t *testing.T, test func(t *testing.T, noSymlinks bool)) {
	for name, noSymlinks := range map[string]bool{"links": false, "files": true} {
		t.Run(name, func(t *testing.T) {
			if !noSymlinks && !convert.SymlinksSupported(t.TempDir()) {
				t.Skip("this host cannot create symbolic links")
			}
			test(t, noSymlinks)
		})
	}
}

func TestRoundTripFileDirectories(t *testing.T) {
	eachLayout(t, testRoundTripFileDirectories)
}

func testRoundTripFileDirectories(t *testing.T, noSymlinks bool) {
	p := produceWith(t, `apiVersion: v1
kind: Secret
metadata: {name: scripts}
stringData: {run.sh: "true", env: "A=1"}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: conf}
data: {app.conf: "x=1"}
---
apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  initContainers:
    - name: prep
      image: busybox
      volumeMounts: [{name: conf, mountPath: /etc/app/app.conf, subPath: app.conf}]
  containers:
    - name: web
      image: nginx
      volumeMounts:
        - {name: scripts, mountPath: /scripts/}
        - {name: conf, mountPath: /etc/app}
        - {name: conf, mountPath: /etc/app/extra}
  volumes:
    - name: scripts
      secret: {secretName: scripts, items: [{key: run.sh, path: bin/run.sh, mode: 0555}, {key: env, path: env}]}
    - {name: conf, configMap: {name: conf}}
`, noSymlinks)
	r, err := Convert(p, "")
	require.NoError(t, err)
	for _, w := range r.Warnings {
		require.NotContains(t, w.Message, "skipped")
	}
	docs := render(t, r)
	pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
	files := map[string]map[string]int32{}
	volumes := map[string]core.Volume{}
	for _, v := range pod.Volumes {
		volumes[v.Name] = v
	}
	for _, c := range append(pod.InitContainers, pod.Containers...) {
		for _, m := range c.VolumeMounts {
			require.Equal(t, c.Name != "web", m.SubPath != "", m.MountPath)
			v, items := volumes[m.Name], []core.KeyToPath(nil)
			if v.Secret != nil {
				items = v.Secret.Items
			} else {
				items = v.ConfigMap.Items
			}
			modes := map[string]int32{}
			for _, item := range items {
				modes[item.Path] = *item.Mode
			}
			if m.SubPath != "" {
				require.Equal(t, map[string]int32{m.SubPath: 0644}, modes)
				continue
			}
			files[m.MountPath] = modes
		}
	}
	require.Equal(t, map[string]map[string]int32{
		"/scripts":       {"bin/run.sh": 0555, "env": 0644},
		"/etc/app":       {"app.conf": 0644},
		"/etc/app/extra": {"app.conf": 0644},
	}, files)
}

const mixedDirectories = `apiVersion: v1
kind: Secret
metadata: {name: keys}
stringData: {token: t0p-secret, run.sh: "true"}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: conf}
data: {app.conf: "x=1"}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: web
          image: nginx
          volumeMounts:
            - {name: keys, mountPath: /etc/keys}
            - {name: conf, mountPath: /etc/app}
      volumes:
        - {name: keys, secret: {secretName: keys, defaultMode: 0400, items: [{key: token, path: token}, {key: run.sh, path: bin/run.sh, mode: 0550}]}}
        - {name: conf, configMap: {name: conf}}
`

func TestFilesAddedInsideDirectories(t *testing.T) {
	type source struct {
		secret bool
		modes  map[string]int32
	}
	keys := source{true, map[string]int32{"token": 0400, "bin/run.sh": 0550}}
	conf := source{false, map[string]int32{"app.conf": 0644}}
	for name, tc := range map[string]struct {
		change func(t *testing.T, p *types.Project, web *types.ServiceConfig)
		want   map[string][]source
	}{
		"nothing": {func(*testing.T, *types.Project, *types.ServiceConfig) {}, map[string][]source{"/etc/keys": {keys}, "/etc/app": {conf}}},
		"bind file": {func(t *testing.T, p *types.Project, web *types.ServiceConfig) {
			file := filepath.Join(p.WorkingDir, "extra.conf")
			require.NoError(t, os.WriteFile(file, []byte("extra"), 0o644))
			for _, dir := range []string{"/etc/app/", "/etc/keys/"} {
				web.Volumes = append(web.Volumes, types.ServiceVolumeConfig{Type: "bind", Source: file, Target: dir + "conf.d/extra.conf"})
			}
		}, map[string][]source{
			"/etc/keys": {{false, map[string]int32{"conf.d/extra.conf": 0444}}, keys},
			"/etc/app":  {{false, map[string]int32{"app.conf": 0644, "conf.d/extra.conf": 0444}}},
		}},
		"x-kubernetes.files": {func(_ *testing.T, _ *types.Project, web *types.ServiceConfig) {
			web.Extensions[xkube.Key].(map[string]any)["files"] = map[string]any{"/etc/keys/note": "n", "/etc/app/start.sh": "s"}
		}, map[string][]source{
			"/etc/keys": {{false, map[string]int32{"note": 0444}}, keys},
			"/etc/app":  {{false, map[string]int32{"app.conf": 0644, "start.sh": 0755}}},
		}},
		"config in Secret directory": {func(_ *testing.T, p *types.Project, web *types.ServiceConfig) {
			p.Configs["added"] = types.ConfigObjConfig{Content: "added"}
			web.Configs = append(web.Configs, types.ServiceConfigObjConfig{Source: "added", Target: "/etc/keys/added", Mode: new(types.FileMode(0o440))})
		}, map[string][]source{"/etc/keys": {{false, map[string]int32{"added": 0440}}, keys}, "/etc/app": {conf}}},
		"secret in ConfigMap directory": {func(_ *testing.T, p *types.Project, web *types.ServiceConfig) {
			p.Secrets["added"] = types.SecretConfig{Content: "t0p-secret"}
			web.Secrets = append(web.Secrets, types.ServiceSecretConfig{Source: "added", Target: "/etc/app/added"})
		}, map[string][]source{"/etc/keys": {keys}, "/etc/app": {conf, {true, map[string]int32{"added": 0644}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			eachLayout(t, func(t *testing.T, noSymlinks bool) {
				p := produceWith(t, mixedDirectories, noSymlinks)
				if p.Configs == nil {
					p.Configs = types.Configs{}
				}
				if p.Secrets == nil {
					p.Secrets = types.Secrets{}
				}
				web := p.Services["web"]
				tc.change(t, p, &web)
				p.Services["web"] = web
				r, err := Convert(p, "")
				require.NoError(t, err)
				docs := render(t, r)
				pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
				volumes := map[string]core.Volume{}
				for _, v := range pod.Volumes {
					volumes[v.Name] = v
				}
				modes := func(items []core.KeyToPath) map[string]int32 {
					m := map[string]int32{}
					for _, item := range items {
						m[item.Path] = *item.Mode
					}
					return m
				}
				got := map[string][]source{}
				for _, m := range pod.Containers[0].VolumeMounts {
					require.Empty(t, m.SubPath, "a file cannot be mounted inside a read-only directory")
					v := volumes[m.Name]
					switch {
					case v.Secret != nil:
						got[m.MountPath] = []source{{true, modes(v.Secret.Items)}}
					case v.ConfigMap != nil:
						got[m.MountPath] = []source{{false, modes(v.ConfigMap.Items)}}
					default:
						require.NotNil(t, v.Projected)
						for _, s := range v.Projected.Sources {
							if s.Secret != nil {
								got[m.MountPath] = append(got[m.MountPath], source{true, modes(s.Secret.Items)})
							} else {
								got[m.MountPath] = append(got[m.MountPath], source{false, modes(s.ConfigMap.Items)})
							}
						}
					}
				}
				require.Equal(t, tc.want, got)
				for key, doc := range docs {
					if strings.HasPrefix(key, "ConfigMap/") {
						require.NotContains(t, doc, "t0p-secret")
					}
				}
			})
		})
	}
}

func TestHostFileInsideDirectoryIsSkipped(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "host.conf")
	require.NoError(t, os.WriteFile(outside, []byte("host"), 0o600))
	p := produceWith(t, mixedDirectories, true)
	web := p.Services["web"]
	web.Volumes = append(web.Volumes, types.ServiceVolumeConfig{Type: "bind", Source: outside, Target: "/etc/app/host.conf"})
	p.Services["web"] = web
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningSkip, Message: "web: skipped bind mount /etc/app/host.conf, Kubernetes cannot mount a host file inside the ConfigMap or Secret directory /etc/app"})
	for _, v := range decode[apps.Deployment](t, render(t, r), "Deployment/web").Spec.Template.Spec.Volumes {
		require.Nil(t, v.HostPath)
	}
}

func TestReadDirectoryRejectsOutsideLinks(t *testing.T) {
	if !convert.SymlinksSupported(t.TempDir()) {
		t.Skip("this host cannot create symbolic links")
	}
	for _, target := range []string{"../outside", "."} {
		root := t.TempDir()
		dir := filepath.Join(root, "dir")
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "outside"), []byte("private"), 0o600))
		require.NoError(t, os.Symlink(target, filepath.Join(dir, "link")))
		_, err := readDirectory(dir)
		require.ErrorContains(t, err, "symbolic link must point to a file or directory below")
	}
}

func TestReadDirectoryRejectsSiblingLinkCycles(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"a", "b", "shared"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, dir), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared", "x"), []byte("1"), 0o600))
	link := func(target, name string) {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skip("this host cannot create symbolic links")
		}
	}
	link("../shared", "a/one")
	link("../shared", "b/two")
	files, err := readDirectory(root)
	require.NoError(t, err)
	require.Len(t, files, 3, "different paths may lead to the same directory")
	link("../b", "a/next")
	link("../a", "b/next")
	_, err = readDirectory(root)
	require.ErrorContains(t, err, "symbolic link must point to a file or directory below")
}

func TestRoundTripPublishNotReadyAddresses(t *testing.T) {
	manifest := func(publish bool) string {
		return fmt.Sprintf(`apiVersion: v1
kind: Service
metadata: {name: peers}
spec: {clusterIP: None, publishNotReadyAddresses: %t, selector: {app: cache}, ports: [{port: 6379}]}
---
apiVersion: v1
kind: Pod
metadata: {name: cache, labels: {app: cache}}
spec: {containers: [{name: cache, image: valkey}]}
`, publish)
	}
	for _, publish := range []bool{false, true} {
		r, err := Convert(produce(t, manifest(publish)), "")
		require.NoError(t, err)
		require.Equal(t, publish, decode[core.Service](t, render(t, r), "Service/peers").Spec.PublishNotReadyAddresses)
	}
}

func testCertificate(t *testing.T) (certificate, private []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"a.test"}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

func TestIngressRoundTrip(t *testing.T) {
	eachLayout(t, func(t *testing.T, noSymlinks bool) {
		certificate, private := testCertificate(t)
		secret := func(name, kind, extra string, crt []byte) string {
			return fmt.Sprintf("---\napiVersion: v1\nkind: Secret\nmetadata: {name: %s%s}\ntype: %s\ndata: {tls.crt: %s, tls.key: %s}\n",
				name, extra, kind, base64.StdEncoding.EncodeToString(crt), base64.StdEncoding.EncodeToString(private))
		}
		ingress := `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: web
  annotations:
    nginx.ingress.kubernetes.io/ssl-redirect: "false"
    nginx.ingress.kubernetes.io/enable-cors: "{{ not a template }}"
spec:
  ingressClassName: nginx
  tls:
    - {hosts: [a.test], secretName: own}
    - {hosts: [b.test], secretName: mounted}
    - {hosts: [c.test], secretName: opaque}
    - {hosts: [d.test], secretName: broken}
    - {hosts: [e.test], secretName: hooked}
  rules:
    - host: a.test
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: web, port: {name: http}}}}
`
		p := produceOptions(t, ingress+`---
apiVersion: v1
kind: Service
metadata: {name: web}
spec: {selector: {app: web}, ports: [{name: http, port: 80}]}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: web
          image: nginx
          volumeMounts:
            - {name: tls, mountPath: /tls}
            - {name: tls, mountPath: /single.key, subPath: tls.key}
      volumes: [{name: tls, secret: {secretName: mounted}}]
`+secret("own", "kubernetes.io/tls", "", certificate)+secret("mounted", "kubernetes.io/tls", "", append(certificate, '\n'))+
			secret("opaque", "Opaque", "", certificate)+secret("broken", "kubernetes.io/tls", "", []byte("no certificate"))+
			secret("hooked", "kubernetes.io/tls", ", annotations: {helm.sh/hook: pre-install}", certificate),
			convert.Options{NoSymlinks: noSymlinks, Ingress: true})
		require.Contains(t, p.Services, "teachart-ingress")
		r, err := Convert(p, "")
		require.NoError(t, err)
		require.Equal(t, []convert.Warning{{Kind: convert.WarningSkip, Message: "web: skipped networks"}}, r.Warnings)
		for name, content := range r.Files {
			require.NotContains(t, content, "teachart-ingress", name)
		}
		docs := render(t, r)
		require.ElementsMatch(t, []string{"Deployment/web", "Service/web", "Ingress/web", "Secret/own", "Secret/mounted", "Secret/opaque", "Secret/broken", "Secret/hooked"},
			slices.Collect(maps.Keys(docs)))

		var original networking.Ingress
		require.NoError(t, yaml.Unmarshal([]byte(ingress), &original))
		require.Equal(t, original, decode[networking.Ingress](t, docs, "Ingress/web"))
		for name, want := range map[string]struct {
			kind core.SecretType
			crt  string
		}{
			"own":     {core.SecretTypeTLS, string(certificate)},
			"mounted": {core.SecretTypeTLS, string(certificate) + "\n"},
			"opaque":  {core.SecretTypeOpaque, string(certificate)},
			"broken":  {core.SecretTypeTLS, "no certificate"},
			"hooked":  {core.SecretTypeTLS, string(certificate)},
		} {
			got := decode[core.Secret](t, docs, "Secret/"+name)
			require.Equal(t, want.kind, got.Type, name)
			require.Equal(t, want.crt, string(got.Data["tls.crt"]), name)
			require.True(t, bytes.Equal(private, got.Data["tls.key"]), name)
			require.Len(t, got.Data, 2, name)
		}

		pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
		require.Len(t, pod.Volumes, 2)
		paths := map[string]string{}
		for _, volume := range pod.Volumes {
			i := slices.IndexFunc(pod.Containers[0].VolumeMounts, func(mount core.VolumeMount) bool { return mount.Name == volume.Name })
			mount := pod.Containers[0].VolumeMounts[i]
			for _, item := range volume.Secret.Items {
				if mount.SubPath == "" || mount.SubPath == item.Path {
					paths[path.Join(mount.MountPath, strings.TrimPrefix(item.Path, mount.SubPath))] = volume.Secret.SecretName + "/" + item.Key
				}
			}
		}
		// The private key is the same in all Secrets, so the file from it alone may come from any of them.
		require.Contains(t, paths["/single.key"], "/tls.key")
		delete(paths, "/single.key")
		require.Equal(t, map[string]string{"/tls/tls.crt": "mounted/tls.crt", "/tls/tls.key": "mounted/tls.key"}, paths)
	})
}
