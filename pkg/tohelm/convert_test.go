// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"helm.sh/helm/v3/pkg/cli/values"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func fixture(t *testing.T, file string) *Result {
	t.Helper()
	options, err := cli.NewProjectOptions([]string{filepath.Join("testdata", file)}, cli.WithName("demo"))
	require.NoError(t, err)
	p, err := options.LoadProject(t.Context())
	require.NoError(t, err)
	r, err := Convert(p, "")
	require.NoError(t, err)
	return r
}

func render(t *testing.T, r *Result, overrides ...string) map[string]string {
	t.Helper()
	return renderDocuments(t, r, false, overrides...)
}

func renderDocuments(t *testing.T, r *Result, includeGroup bool, overrides ...string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, r.Write(dir))
	chart, err := helmchart.Load(dir, helmchart.Source{Ref: dir})
	require.NoError(t, err)
	require.Equal(t, "v2", chart.Metadata.APIVersion)
	require.Equal(t, "0.1.0", chart.Metadata.Version)
	out, err := helmchart.Render(chart, helmchart.RenderOptions{Namespace: "test", ReleaseName: "other", Values: values.Options{Values: overrides}})
	require.NoError(t, err)
	docs := map[string]string{}
	for _, m := range out.Manifests {
		for _, doc := range strings.Split(m.Content, "\n---\n") {
			var meta metav1.PartialObjectMetadata
			require.NoError(t, yaml.Unmarshal([]byte(doc), &meta))
			if meta.Kind == "" {
				continue
			}
			key := meta.Kind + "/" + meta.Name
			if includeGroup {
				key = meta.GroupVersionKind().Group + "/" + key
			}
			require.NotContains(t, docs, key)
			docs[key] = doc
		}
	}
	return docs
}

func decode[T any](t *testing.T, docs map[string]string, key string) T {
	t.Helper()
	var v T
	require.Contains(t, docs, key)
	require.NoError(t, yaml.UnmarshalStrict([]byte(docs[key]), &v))
	return v
}

func TestMapping(t *testing.T) {
	r := fixture(t, "compose.yaml")
	warnings := fmt.Sprint(r.Warnings)
	for _, s := range []string{"network_mode", "networks", "logging", "build", "container_name", "depends_on backend", "skipped ports", "multiple times", "no Service", "/unused", "/etc/localtime"} {
		require.Contains(t, warnings, s)
	}
	require.NotContains(t, warnings, "docker.sock")
	require.Contains(t, r.Files["templates/NOTES.txt"], "port-forward service/web")
	docs := render(t, r)
	d := decode[apps.Deployment](t, docs, "Deployment/web")
	require.EqualValues(t, 2, *d.Spec.Replicas)
	require.EqualValues(t, "Recreate", d.Spec.Strategy.Type)
	pod := d.Spec.Template.Spec
	require.Equal(t, "app", pod.ServiceAccountName)
	require.Len(t, pod.InitContainers, 2)
	require.Equal(t, "prepare", pod.InitContainers[0].Name)
	require.Equal(t, "setup", pod.InitContainers[1].Name)
	require.Empty(t, pod.InitContainers[1].Ports)
	c := pod.Containers[0]
	require.Equal(t, "registry.example:5000/web:2.0", c.Image)
	require.Equal(t, []string{"/bin/sh", "-c"}, c.Command)
	require.Equal(t, []string{"echo {{ literal }}"}, c.Args)
	require.Equal(t, "/site", c.WorkingDir)
	require.Equal(t, []core.EnvVar{{Name: "ENV_FILE", Value: "value"}, {Name: "MESSAGE", Value: "override"}}, c.Env)
	sec := c.SecurityContext
	require.True(t, *sec.Privileged)
	require.EqualValues(t, 123, *sec.RunAsUser)
	require.EqualValues(t, 456, *sec.RunAsGroup)
	require.Equal(t, []core.Capability{"NET_ADMIN"}, sec.Capabilities.Add)
	require.Equal(t, []core.Capability{"ALL"}, sec.Capabilities.Drop)
	require.Equal(t, c.LivenessProbe, c.ReadinessProbe)
	probe := c.LivenessProbe
	require.Equal(t, []string{"/bin/sh", "-c", "echo ok"}, probe.Exec.Command)
	require.EqualValues(t, 12, probe.PeriodSeconds)
	require.EqualValues(t, 3, probe.TimeoutSeconds)
	require.EqualValues(t, 4, probe.FailureThreshold)
	require.Equal(t, "500m", c.Resources.Limits.Cpu().String())
	require.Equal(t, "16Mi", c.Resources.Requests.Memory().String())
	backend := decode[apps.Deployment](t, docs, "Deployment/backend").Spec.Template.Spec
	require.Len(t, backend.InitContainers, 1)
	require.Equal(t, []string{"/ready"}, backend.Containers[0].ReadinessProbe.Exec.Command)
	for k, policy := range map[string]string{"retry": "OnFailure", "standalone": "Never"} {
		require.EqualValues(t, policy, decode[batch.Job](t, docs, "Job/"+k).Spec.Template.Spec.RestartPolicy)
	}
	s := decode[core.Service](t, docs, "Service/web")
	require.EqualValues(t, "NodePort", s.Spec.Type)
	require.Len(t, s.Spec.Ports, 4)
	require.EqualValues(t, 30080, s.Spec.Ports[0].NodePort)
	require.EqualValues(t, "UDP", s.Spec.Ports[1].Protocol)
	require.Zero(t, s.Spec.Ports[1].NodePort)
	require.EqualValues(t, 443, s.Spec.Ports[2].Port)
	require.Equal(t, 8888, s.Spec.Ports[3].TargetPort.IntValue())
	require.EqualValues(t, "ClusterIP", decode[core.Service](t, docs, "Service/backend").Spec.Type)
	require.NotContains(t, docs, "Service/retry")
	for _, name := range []string{"shared", "web-missing"} {
		pvc := decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/"+name)
		require.Equal(t, "1Gi", pvc.Spec.Resources.Requests.Storage().String())
		require.Nil(t, pvc.Spec.StorageClassName)
		require.EqualValues(t, "ReadWriteOnce", pvc.Spec.AccessModes[0])
	}
	require.Equal(t, "web-missing", pod.InitContainers[1].VolumeMounts[0].Name)
	volumes := map[string]core.Volume{}
	for _, v := range pod.Volumes {
		volumes[v.Name] = v
	}
	modes := map[string]int32{}
	for _, mount := range c.VolumeMounts {
		v := volumes[mount.Name]
		switch {
		case v.ConfigMap != nil:
			item := v.ConfigMap.Items[0]
			modes[mount.MountPath] = *item.Mode
			cfg := decode[core.ConfigMap](t, docs, "ConfigMap/"+v.ConfigMap.Name)
			require.Contains(t, cfg.Data, mount.SubPath)
			if mount.MountPath == "/hello.sh" {
				require.Equal(t, "echo {{ .Release.Name }}", cfg.Data[mount.SubPath])
			}
		case v.Secret != nil:
			modes[mount.MountPath] = *v.Secret.Items[0].Mode
			secret := decode[core.Secret](t, docs, "Secret/"+v.Secret.SecretName)
			require.Contains(t, string(secret.Data[mount.SubPath]), "ENV_FILE=value")
		case v.HostPath != nil:
			require.True(t, mount.ReadOnly)
			require.Equal(t, "/etc/localtime", v.HostPath.Path)
		}
	}
	require.Equal(t, map[string]int32{"/inline": 0444, "/etc/config": 0400, "/test.env": 0444, "/hello.sh": 0755, "/run/secrets/start.sh": 0755}, modes)
	sa := decode[core.ServiceAccount](t, docs, "ServiceAccount/app")
	require.Empty(t, sa.Namespace)
	require.Equal(t, `{{ fail "unsafe" }}`, sa.Annotations["literal"])
	changed := render(t, r, "services.web.env.MESSAGE=changed", "services.web.replicas=3", "services.web.image.tag=next", "persistence.shared.storageClass=nfs")
	web := decode[apps.Deployment](t, changed, "Deployment/web")
	require.EqualValues(t, 3, *web.Spec.Replicas)
	require.Equal(t, "changed", web.Spec.Template.Spec.Containers[0].Env[1].Value)
	require.Contains(t, web.Spec.Template.Spec.Containers[0].Image, ":next")
	require.Equal(t, "nfs", *decode[core.PersistentVolumeClaim](t, changed, "PersistentVolumeClaim/shared").Spec.StorageClassName)
}

func TestAnonymousVolumes(t *testing.T) {
	r := fixture(t, "anonymous.yaml")
	require.ElementsMatch(t, []convert.Warning{
		{Kind: convert.WarningNotice, Message: "grafana: no ports or expose, no Service generated"},
		{Kind: convert.WarningNotice, Message: "grafana: mapped anonymous volume at /var/lib/grafana-search to emptyDir"},
		{Kind: convert.WarningNotice, Message: "grafana: mapped anonymous volume at /scratch to emptyDir"},
	}, r.Warnings)
	for path, body := range r.Files {
		require.NotContains(t, path+body, "grafana-volume-permissions")
		require.NotContains(t, body, "helper-data")
	}
	docs := render(t, r)
	require.Len(t, docs, 1)
	pod := decode[apps.Deployment](t, docs, "Deployment/grafana").Spec.Template.Spec
	require.Empty(t, pod.InitContainers)
	require.Len(t, pod.Containers, 1)
	require.Len(t, pod.Volumes, 2)
	volumes := map[string]bool{}
	for _, v := range pod.Volumes {
		require.NotNil(t, v.EmptyDir)
		require.NotContains(t, volumes, v.Name)
		volumes[v.Name] = true
	}
	mounts := map[string]bool{}
	for _, m := range pod.Containers[0].VolumeMounts {
		require.Contains(t, volumes, m.Name)
		delete(volumes, m.Name)
		mounts[m.MountPath] = m.ReadOnly
	}
	require.Equal(t, map[string]bool{"/var/lib/grafana-search": false, "/scratch": true}, mounts)
}

func TestComposeOnlyDependencyKeepsNamedPVC(t *testing.T) {
	volume := types.ServiceVolumeConfig{Type: "volume", Source: "data", Target: "/data", Volume: &types.ServiceVolumeVolume{NoCopy: true}}
	p := &types.Project{Name: "demo", Volumes: types.Volumes{"data": {}}, Services: types.Services{
		"db": {Image: "db", Volumes: []types.ServiceVolumeConfig{volume}, DependsOn: types.DependsOnConfig{"db-volume-permissions": {Required: true}}},
		"db-volume-permissions": {
			Image: "alpine:3.25.1", User: "root", Restart: "no",
			Command: types.ShellCommand{"chmod", "0777", "/data"}, Volumes: []types.ServiceVolumeConfig{volume},
			Extensions: types.Extensions{"x-kubernetes": map[string]any{"composeOnly": true}},
		},
	}}
	r, err := Convert(p, "")
	require.NoError(t, err)
	docs := render(t, r)
	require.Len(t, docs, 2)
	require.Contains(t, docs, "PersistentVolumeClaim/data")
	pod := decode[apps.Deployment](t, docs, "Deployment/db").Spec.Template.Spec
	require.Equal(t, "data", pod.Volumes[0].PersistentVolumeClaim.ClaimName)
}

func TestGiteaInitDependencies(t *testing.T) {
	r := fixture(t, "gitea-init.yaml")
	require.Contains(t, r.Warnings, convert.Warning{Kind: convert.WarningSkip, Message: "runner: skipped depends_on gitea, Kubernetes does not guarantee startup order"})
	docs := render(t, r)
	runner := decode[apps.Deployment](t, docs, "Deployment/runner").Spec.Template.Spec
	require.Empty(t, runner.InitContainers)
	require.Empty(t, runner.Volumes)
	require.Empty(t, runner.Containers[0].VolumeMounts)
	gitea := decode[apps.Deployment](t, docs, "Deployment/gitea").Spec.Template.Spec
	require.Len(t, gitea.InitContainers, 2)
	for i, name := range []string{"gitea-init", "gitea-config"} {
		c := gitea.InitContainers[i]
		require.Equal(t, name, c.Name)
		require.Equal(t, "/data", c.VolumeMounts[0].MountPath)
		require.Equal(t, gitea.Containers[0].VolumeMounts[0].Name, c.VolumeMounts[0].Name)
	}
	require.Equal(t, "data", gitea.Volumes[0].PersistentVolumeClaim.ClaimName)
	require.Equal(t, new(int64), gitea.InitContainers[0].SecurityContext.RunAsUser)
}

func TestRootUserAndGroup(t *testing.T) {
	zero, thousand := int64(0), int64(1000)
	for _, tc := range []struct {
		user     string
		uid, gid *int64
		skipped  string
	}{
		{"root", &zero, nil, ""},
		{"root:root", &zero, &zero, ""},
		{"0:root", &zero, &zero, ""},
		{"root:1000", &zero, &thousand, ""},
		{"app:root", nil, &zero, "app"},
		{"root:staff", &zero, nil, "staff"},
	} {
		t.Run(tc.user, func(t *testing.T) {
			p := &types.Project{Name: "demo", Services: types.Services{"web": {Image: "app", User: tc.user}}}
			r, err := Convert(p, "")
			require.NoError(t, err)
			var skipped []string
			for _, w := range r.Warnings {
				if w.Kind == convert.WarningSkip {
					skipped = append(skipped, w.Message)
				}
			}
			if tc.skipped == "" {
				require.Empty(t, skipped)
			} else {
				require.Equal(t, []string{"web: skipped non-numeric user or group " + tc.skipped}, skipped)
			}
			sec := decode[apps.Deployment](t, render(t, r), "Deployment/web").Spec.Template.Spec.Containers[0].SecurityContext
			require.NotNil(t, sec)
			require.Equal(t, tc.uid, sec.RunAsUser)
			require.Equal(t, tc.gid, sec.RunAsGroup)
		})
	}
}

func TestRestore(t *testing.T) {
	r := fixture(t, "roundtrip.yaml")
	warnings := fmt.Sprint(r.Warnings)
	for _, s := range []string{"ignored replicas=3", "db-2", "gone"} {
		require.Contains(t, warnings, s)
	}
	docs := render(t, r)
	require.Len(t, docs, 4)
	sts := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec
	require.Len(t, sts.Template.Spec.InitContainers, 1)
	require.Equal(t, "data", sts.Template.Spec.InitContainers[0].VolumeMounts[0].Name)
	require.Len(t, sts.Template.Spec.Containers, 2)
	require.Equal(t, "exporter:1", sts.Template.Spec.Containers[1].Image)
	require.EqualValues(t, 2, *sts.Replicas)
	require.EqualValues(t, "Parallel", sts.PodManagementPolicy)
	require.Equal(t, "headless", sts.ServiceName)
	require.Equal(t, "data", sts.VolumeClaimTemplates[0].Name)
	require.Equal(t, "3Gi", sts.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String())
	c := sts.Template.Spec.Containers[0]
	require.Equal(t, "data", c.VolumeMounts[0].Name)
	require.Equal(t, "/live", c.LivenessProbe.HTTPGet.Path)
	require.Equal(t, "postgres", c.ReadinessProbe.TCPSocket.Port.StrVal)
	require.Equal(t, []string{"check"}, c.StartupProbe.Exec.Command)
	h := decode[core.Service](t, docs, "Service/headless").Spec
	require.Equal(t, "None", h.ClusterIP)
	require.Equal(t, "postgres", h.Ports[0].TargetPort.StrVal)
	for k, v := range h.Selector {
		require.Equal(t, v, sts.Template.Labels[k])
	}
	external := decode[core.Service](t, docs, "Service/public-db").Spec
	require.EqualValues(t, "LoadBalancer", external.Type)
	require.EqualValues(t, 30080, external.Ports[0].NodePort)
	pvc := decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/shared").Spec
	require.EqualValues(t, "ReadWriteMany", pvc.AccessModes[0])
	require.Equal(t, "4Gi", pvc.Resources.Requests.Storage().String())
	require.Equal(t, "nfs", *pvc.StorageClassName)
}

func TestSingleClaim(t *testing.T) {
	var svc types.ServiceConfig
	svc.Image = "db:1"
	svc.Volumes = []types.ServiceVolumeConfig{{Type: "volume", Source: "data", Target: "/data"}}
	svc.Extensions = types.Extensions{"x-kubernetes": object{"statefulSet": object{
		"name": "db", "ordinal": 0, "replicas": 1, "serviceName": "db",
		"volumeClaimTemplates": []object{{"metadata": object{"name": "data"}, "spec": object{"accessModes": []string{"ReadWriteOnce"}}}},
	}}}
	r, err := Convert(&types.Project{Name: "demo", Services: types.Services{"db": svc}}, "")
	require.NoError(t, err)
	docs := render(t, r)
	require.Len(t, docs, 1)
	pod := decode[apps.StatefulSet](t, docs, "StatefulSet/db").Spec.Template.Spec
	require.Empty(t, pod.Volumes)
	require.Equal(t, "data", pod.Containers[0].VolumeMounts[0].Name)
}

func TestBoundaries(t *testing.T) {
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	require.NoError(t, os.Mkdir(scripts, 0700))
	for _, file := range []string{"one.sh", "two"} {
		require.NoError(t, os.WriteFile(filepath.Join(scripts, file), []byte(file), 0600))
	}
	var svc types.ServiceConfig
	svc.Image = "test"
	svc.Volumes = []types.ServiceVolumeConfig{{Type: "bind", Source: scripts, Target: `\scripts`}}
	key := strings.Repeat("Web_", 20)
	p := &types.Project{Name: "demo", WorkingDir: dir, Services: types.Services{key: svc}}
	r, err := Convert(p, scripts)
	require.NoError(t, err)
	require.Len(t, dns(key), 63)
	require.NotEqual(t, dns(key), dns(key+"x"))
	d := decode[apps.Deployment](t, render(t, r), "Deployment/"+dns(key))
	require.Equal(t, "/scripts", d.Spec.Template.Spec.Containers[0].VolumeMounts[0].MountPath)
	items := d.Spec.Template.Spec.Volumes[0].ConfigMap.Items
	require.Len(t, items, 2)
	require.EqualValues(t, 0755, *items[0].Mode)
	require.EqualValues(t, 0444, *items[1].Mode)
	r, err = Convert(p, "")
	require.NoError(t, err)
	require.Contains(t, fmt.Sprint(r.Warnings), "will not be copied")
	require.NoError(t, os.WriteFile(filepath.Join(scripts, "two"), make([]byte, maxFile+1), 0600))
	_, err = Convert(p, scripts)
	require.ErrorContains(t, err, "two exceeds 1 MiB")
	svc.Restart = "no"
	svc.DependsOn = types.DependsOnConfig{"b": {}}
	p.Services = types.Services{"a": svc}
	svc.DependsOn = types.DependsOnConfig{"a": {}}
	p.Services["b"] = svc
	_, err = Convert(p, "")
	require.ErrorContains(t, err, "a -> b -> a")
	svc.Image = ""
	svc.Build = &types.BuildConfig{}
	p.Services["a"] = svc
	_, err = Convert(p, "")
	require.ErrorContains(t, err, "services.a: image")
}
