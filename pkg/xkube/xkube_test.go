// Copyright © 2024 TeaChart Authors

package xkube

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestInheritedEnvironment(t *testing.T) {
	decode := func(items ...any) (Workload, error) {
		return DecodeService("web", map[string]any{Key: map[string]any{"container": map[string]any{"envFrom": items}}})
	}
	entry := map[string]any{"name": "TEXT", "value": ""}
	w, err := decode(entry)
	require.NoError(t, err)
	require.Equal(t, []InheritedEnv{{Name: "TEXT", Value: ""}}, w.Container.EnvFrom)
	for field, item := range map[string]any{
		"name":  map[string]any{"value": "x"},
		"value": map[string]any{"name": "X", "value": 123},
		"typo":  map[string]any{"name": "X", "value": "x", "typo": true},
	} {
		_, err = decode(item)
		require.ErrorContains(t, err, "services.web.x-kubernetes.container.envFrom[0]."+field)
	}
	_, err = decode(entry, entry)
	require.ErrorContains(t, err, "envFrom[1].name")
}

func TestVolumeEmptyDir(t *testing.T) {
	for _, value := range []bool{false, true} {
		v, err := DecodeVolume("work", map[string]any{Key: map[string]any{"emptyDir": value}})
		require.NoError(t, err)
		require.Equal(t, value, v.EmptyDir)
	}
	for _, value := range []any{"true", 1, nil} {
		_, err := DecodeVolume("work", map[string]any{Key: map[string]any{"emptyDir": value}})
		require.ErrorContains(t, err, "volumes.work.x-kubernetes.emptyDir")
	}
}

func TestVolumeClaim(t *testing.T) {
	v, err := DecodeVolume("data", map[string]any{Key: map[string]any{"claim": map[string]any{"namespace": "apps", "name": "data.v1"}}})
	require.NoError(t, err)
	require.Equal(t, &Claim{Namespace: "apps", Name: "data.v1"}, v.Claim)
	for _, claim := range []map[string]any{{"name": "data"}, {"namespace": "apps"}, {"namespace": "apps", "name": "data", "typo": true}} {
		_, err := DecodeVolume("data", map[string]any{Key: map[string]any{"claim": claim}})
		require.ErrorContains(t, err, "volumes.data.x-kubernetes.claim")
	}
	p, err := DecodeProject(map[string]any{Key: map[string]any{"namespace": "apps"}})
	require.NoError(t, err)
	require.Equal(t, "apps", p.Namespace)
}

func TestComposeOnly(t *testing.T) {
	for _, value := range []bool{false, true} {
		w, err := DecodeService("helper", map[string]any{Key: map[string]any{"composeOnly": value}})
		require.NoError(t, err)
		require.Equal(t, value, w.ComposeOnly)
	}
	for _, value := range []any{"true", 1, nil} {
		_, err := DecodeService("helper", map[string]any{Key: map[string]any{"composeOnly": value}})
		require.ErrorContains(t, err, "services.helper.x-kubernetes.composeOnly")
	}
}

func TestComposeOnlyDependsOn(t *testing.T) {
	w, err := DecodeService("init", map[string]any{Key: map[string]any{"composeOnlyDependsOn": []any{"db"}}})
	require.NoError(t, err)
	require.Equal(t, []string{"db"}, w.ComposeOnlyDependsOn)
	for _, value := range []any{"db", []any{1}, []any{nil}, nil} {
		_, err := DecodeService("init", map[string]any{Key: map[string]any{"composeOnlyDependsOn": value}})
		require.ErrorContains(t, err, "services.init.x-kubernetes.composeOnlyDependsOn")
	}
}

func TestComposeOnlyHealthcheck(t *testing.T) {
	w, err := DecodeService("web", map[string]any{Key: map[string]any{"composeOnlyHealthcheck": true}})
	require.NoError(t, err)
	require.True(t, w.ComposeOnlyHealthcheck)
	_, err = DecodeService("web", map[string]any{Key: map[string]any{"composeOnlyHealthcheck": "true"}})
	require.ErrorContains(t, err, "services.web.x-kubernetes.composeOnlyHealthcheck")
}

func TestPodIdentity(t *testing.T) {
	for field, invalid := range map[string][]any{"pod": {true, 1, nil}, "index": {"1", -1, 1.5, nil}} {
		for _, value := range invalid {
			_, err := DecodeService("web", map[string]any{Key: map[string]any{"container": map[string]any{field: value}}})
			require.ErrorContains(t, err, "services.web.x-kubernetes.container."+field)
		}
	}
}

func TestContainerPrimary(t *testing.T) {
	for _, primary := range []bool{true, false} {
		w, err := DecodeService("web", map[string]any{Key: map[string]any{"container": map[string]any{"primary": primary}}})
		require.NoError(t, err)
		require.Equal(t, primary, w.Container.Primary)
	}
	for _, invalid := range []any{"true", 1, nil} {
		_, err := DecodeService("web", map[string]any{Key: map[string]any{"container": map[string]any{"primary": invalid}}})
		require.ErrorContains(t, err, "services.web.x-kubernetes.container.primary")
	}
}

func TestContainerPortPresence(t *testing.T) {
	for _, ports := range [][]corev1.ContainerPort{nil, {}} {
		w, err := DecodeService("web", map[string]any{Key: Workload{Container: Container{Ports: ports}}})
		require.NoError(t, err)
		require.Equal(t, ports, w.Container.Ports)
	}
}

func TestContainerSidecar(t *testing.T) {
	for _, sidecar := range []bool{true, false} {
		w, err := DecodeService("proxy", map[string]any{Key: map[string]any{"container": map[string]any{"sidecar": sidecar}}})
		require.NoError(t, err)
		require.Equal(t, sidecar, w.Container.Sidecar)
	}
	for _, invalid := range []any{"true", 1, nil} {
		_, err := DecodeService("proxy", map[string]any{Key: map[string]any{"container": map[string]any{"sidecar": invalid}}})
		require.ErrorContains(t, err, "services.proxy.x-kubernetes.container.sidecar")
	}
}

func TestStrictService(t *testing.T) {
	for field, raw := range map[string]any{
		"serviceAcount: unknown field":  map[string]any{"serviceAcount": "name"},
		"serviceAccountName":            map[string]any{"serviceAccountName": true},
		"environment.KEY":               map[string]any{"environment": map[string]any{"KEY": 42}},
		"files":                         map[string]any{"files": []string{"a"}},
		"excludeVolumes[0]":             map[string]any{"excludeVolumes": []any{nil}},
		"ports[0].nodePort":             map[string]any{"ports": []any{map[string]any{"port": 80, "nodePort": 30000}}},
		"ports[0].port":                 map[string]any{"ports": []any{map[string]any{"port": "80"}}},
		"ports[0].protocol":             map[string]any{"ports": []any{map[string]any{"port": 80, "protocol": "HTTP"}}},
		"ports[0].targetPort":           map[string]any{"ports": []any{map[string]any{"port": 80, "targetPort": false}}},
		"statefulSet.ordinal":           map[string]any{"statefulSet": map[string]any{"name": "db"}},
		"livenessProbe.httpGet.unknown": map[string]any{"livenessProbe": map[string]any{"httpGet": map[string]any{"unknown": true}}},
		"readinessProbe.tcpSocket.port": map[string]any{"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": true}}},
		"startupProbe":                  map[string]any{"startupProbe": "wrong"},
	} {
		t.Run(field, func(t *testing.T) {
			_, err := DecodeService("web", map[string]any{Key: raw})
			require.ErrorContains(t, err, "services.web.x-kubernetes."+field)
		})
	}
}

func TestStatefulSetServiceName(t *testing.T) {
	decode := func(changes map[string]any, remove ...string) (Workload, error) {
		set := map[string]any{"name": "db", "ordinal": 0, "replicas": 1}
		maps.Copy(set, changes)
		for _, field := range remove {
			delete(set, field)
		}
		return DecodeService("db", map[string]any{Key: map[string]any{"statefulSet": set}})
	}
	const path = "services.db.x-kubernetes.statefulSet"

	w, err := decode(nil)
	require.NoError(t, err)
	require.Empty(t, w.StatefulSet.ServiceName)
	for _, value := range []string{"", "peers", "0-db", strings.Repeat("a", 63)} {
		w, err := decode(map[string]any{"serviceName": value})
		require.NoError(t, err, "serviceName %q", value)
		require.Equal(t, value, w.StatefulSet.ServiceName)
	}

	_, err = decode(map[string]any{"serviceName": nil})
	require.ErrorContains(t, err, path+".serviceName: unexpected null")
	for value, rule := range map[string]string{
		"db.peers":              "must not contain dots",
		"Peers":                 "a lowercase RFC 1123 label must consist of",
		"my_db":                 "a lowercase RFC 1123 label must consist of",
		strings.Repeat("a", 64): "must be no more than 63 characters",
	} {
		_, err := decode(map[string]any{"serviceName": value})
		require.ErrorContains(t, err, path+`.serviceName "`+value+`": `)
		require.ErrorContains(t, err, rule)
	}

	for _, field := range []string{"name", "ordinal", "replicas"} {
		_, err := decode(nil, field)
		require.EqualError(t, err, path+"."+field+": required")
	}
	for field, value := range map[string]any{"name": "", "ordinal": -1, "replicas": -1} {
		_, err := decode(map[string]any{field: value})
		require.EqualError(t, err, path+": invalid name, ordinal or replicas")
	}
}

func TestEmbeddedObjects(t *testing.T) {
	port := map[string]any{"port": 9000, "protocol": "SCTP"}
	_, err := DecodeProject(map[string]any{Key: map[string]any{
		"manifests": []any{map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"creationTimestamp": nil}}},
		"services":  []any{map[string]any{"name": "app", "selector": []string{"app"}, "ports": []any{port}}},
	}})
	require.NoError(t, err)
	w, err := DecodeService("app", map[string]any{Key: map[string]any{
		"ports":         []any{port},
		"container":     map[string]any{"ports": []any{map[string]any{"containerPort": 9000, "protocol": "SCTP"}}, "env": []any{map[string]any{"name": "KEY", "valueFrom": nil}}},
		"livenessProbe": map[string]any{"tcpSocket": map[string]any{"port": 9000}, "terminationGracePeriodSeconds": nil},
		"statefulSet": map[string]any{"name": "app", "serviceName": "app", "ordinal": 0, "replicas": 1,
			"volumeClaimTemplates": []any{map[string]any{"metadata": map[string]any{"name": "data", "creationTimestamp": nil}, "spec": map[string]any{"storageClassName": nil}}}},
	}})
	require.NoError(t, err)
	require.EqualValues(t, "SCTP", w.Container.Ports[0].Protocol)
	for field, raw := range map[string]any{
		"container.command[0]":        map[string]any{"container": map[string]any{"command": []any{nil}}},
		"container.env[0]":            map[string]any{"container": map[string]any{"env": []any{nil}}},
		"container.typo":              map[string]any{"container": map[string]any{"typo": 1}},
		"container.ports[0].protocol": map[string]any{"container": map[string]any{"ports": []any{map[string]any{"containerPort": 80, "protocol": "HTTP"}}}},
		"livenessProbe":               map[string]any{"livenessProbe": nil},
		"statefulSet.volumes.data":    map[string]any{"statefulSet": map[string]any{"volumes": map[string]any{"data": nil}}},
	} {
		_, err = DecodeService("app", map[string]any{Key: raw})
		require.ErrorContains(t, err, "services.app.x-kubernetes."+field)
	}
}

func TestStrictProjectAndVolume(t *testing.T) {
	for field, raw := range map[string]any{
		"manifests": false,
		"services":  []any{map[string]any{"name": "invalid", "selector": []string{}, "ports": []Port{}, "type": "Bad"}},
		"unknown":   true,
	} {
		_, err := DecodeProject(map[string]any{Key: map[string]any{field: raw}})
		require.ErrorContains(t, err, Key+"."+field)
	}
	_, err := DecodeVolume("data", map[string]any{Key: map[string]any{"accessModes": "RWX"}})
	require.ErrorContains(t, err, "volumes.data.x-kubernetes.accessModes")
	_, err = DecodeVolume("data", map[string]any{Key: map[string]any{"Size": "1Gi"}})
	require.ErrorContains(t, err, "volumes.data.x-kubernetes.Size: unknown field")
	_, err = DecodeService("web", map[string]any{Key: []any{}})
	require.ErrorContains(t, err, "services.web.x-kubernetes: expected object")
}

func TestPodSecurityContext(t *testing.T) {
	decode := func(raw any) (Workload, error) {
		return DecodeService("web", map[string]any{Key: map[string]any{"podSecurityContext": raw}})
	}
	w, err := decode(map[string]any{"fsGroup": 0, "fsGroupChangePolicy": "Always", "supplementalGroups": []any{1, 2}})
	require.NoError(t, err)
	require.Equal(t, &PodSecurityContext{FSGroup: new(int64), FSGroupChangePolicy: "Always", SupplementalGroups: []int64{1, 2}}, w.PodSecurityContext)
	for field, raw := range map[string]any{
		"":                       nil,
		".fsGroup":               map[string]any{"fsGroup": -1},
		".fsGroupChangePolicy":   map[string]any{"fsGroupChangePolicy": "Never"},
		".supplementalGroups[0]": map[string]any{"supplementalGroups": []any{"1000"}},
		".supplementalGroups[1]": map[string]any{"supplementalGroups": []any{1, 1 << 31}},
		".runAsUser":             map[string]any{"runAsUser": 1000},
	} {
		_, err = decode(raw)
		require.ErrorContains(t, err, "services.web.x-kubernetes.podSecurityContext"+field)
	}
}

func TestFileDirectories(t *testing.T) {
	decode := func(dir any) (Workload, error) {
		return DecodeService("web", map[string]any{Key: map[string]any{"fileDirectories": []any{dir}}})
	}
	w, err := decode(map[string]any{"path": "/etc/app", "secret": true, "defaultMode": 0o400, "modes": map[string]any{"bin/run.sh": 0o555}})
	require.NoError(t, err)
	mode := 0o400
	require.Equal(t, []FileDirectory{{Path: "/etc/app", Secret: true, DefaultMode: &mode, Modes: map[string]int{"bin/run.sh": 0o555}}}, w.FileDirectories)
	for _, value := range []any{
		"/etc/app", nil, map[string]any{}, map[string]any{"path": "etc/app"}, map[string]any{"path": "/a", "kind": "Secret"},
		map[string]any{"path": "/a", "defaultMode": 0o1000}, map[string]any{"path": "/a", "modes": map[string]any{"x": -1}},
	} {
		_, err := decode(value)
		require.ErrorContains(t, err, "services.web.x-kubernetes.fileDirectories")
	}
}
