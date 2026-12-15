// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func produce(t *testing.T, manifest string) *types.Project {
	t.Helper()
	r, err := convert.Convert([]convert.Input{{Name: "input.yaml", Content: manifest}}, convert.Options{ProjectName: "demo", Namespace: "compose-ns"})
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

func TestRoundTripPortlessTargets(t *testing.T) {
	p := produceFixture(t, "portless.yaml")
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
	p := produceFixture(t, "portless.yaml")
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
	p := produceFixture(t, "portless.yaml")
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
	p := produceFixture(t, "sidecar.yaml")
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
		web := decode[apps.Deployment](t, render(t, r, overrides...), "Deployment/web-nginx")
		env := web.Spec.Template.Spec.Containers[0].Env
		names := []string{}
		for _, e := range env {
			names = append(names, e.Name)
		}
		require.Equal(t, []string{"REGION", "POD_NAME", "ADDRESS", "NEXT", "ADDED"}, names)
		return env
	}
	env := environment()
	require.Equal(t, "metadata.name", env[1].ValueFrom.FieldRef.FieldPath)
	require.Equal(t, "$(REGION)-$(POD_NAME)", env[2].Value)
	resolved := map[string]string{}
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
	env = environment("services.web-nginx.env.ADDRESS=changed")
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: "changed"}, env[2])
	svc.Extensions[xkube.Key].(object)["environment"] = object{"POD_NAME": "fixed", "ADDRESS": "custom"}
	env = environment()
	require.Equal(t, core.EnvVar{Name: "POD_NAME", Value: "fixed"}, env[1])
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: "custom"}, env[2])
	env = environment("services.web-nginx.env.POD_NAME=override", "services.web-nginx.env.ADDRESS=")
	require.Equal(t, core.EnvVar{Name: "POD_NAME", Value: "override"}, env[1])
	require.Equal(t, core.EnvVar{Name: "ADDRESS", Value: ""}, env[2])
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
				web := decode[apps.Deployment](t, render(t, r, overrides...), "Deployment/app")
				env := web.Spec.Template.Spec.Containers[0].Env
				require.Len(t, env, 11)
				require.ElementsMatch(t, []core.EnvVar{
					{Name: "HOST", Value: "some-host"}, {Name: "REGION", Value: "east"},
					{Name: "TEXT", Value: "$$(HOST)"}, {Name: "COST", Value: "$$1 $$$$"},
				}, env[:4])
				require.Equal(t, []core.EnvVar{
					{Name: "ADDRESS", Value: "$(REGION)"}, {Name: "REGION", Value: finalRegion},
					{Name: "VERSION", Value: "first"}, {Name: "COPY", Value: "$(VERSION)"},
					{Name: "VERSION", Value: finalVersion}, {Name: "AFTER", Value: "$(REGION)-$(VERSION)"},
					{Name: "ADDED", Value: "added"},
				}, env[4:])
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
