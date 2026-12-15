// Copyright © 2024 TeaChart Authors

package xkube

import (
	"testing"

	"github.com/stretchr/testify/require"
)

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
