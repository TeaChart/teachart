// Copyright © 2026 TeaChart Authors

package convert

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSecretEnv(t *testing.T) {
	sources := joinDocs(`apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {host: db}`, `apiVersion: v1
kind: Secret
metadata: {name: creds}
stringData: {pin: '1234', user: admin}`)

	r := convertManifest(t, joinDocs(sources, workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: peers", `
initContainers:
- name: prep
  image: busybox
  env: [{name: PIN, valueFrom: {secretKeyRef: {name: creds, key: pin}}}]
containers:
- name: db
  image: postgres
  envFrom:
  - {prefix: CFG_, configMapRef: {name: settings}}
  - {prefix: SEC_, secretRef: {name: creds}}
  env:
  - {name: EARLY, value: '$(GREETING)'}
  - {name: GREETING, valueFrom: {secretKeyRef: {name: creds, key: pin}}}
  - {name: HOST, valueFrom: {configMapKeyRef: {name: settings, key: host}}}
  - {name: URL, value: '$(SEC_user)@$(HOST)'}
  - {name: NESTED, value: 'x-$(URL)'}
  - {name: ESCAPED, value: '$$(GREETING)'}
  - {name: PLAIN, value: '$(HOST) $(CFG_host)'}
  - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}`), deployment("web", `
containers:
- name: web
  image: nginx
  env:
  - {name: OVERWRITTEN, valueFrom: {secretKeyRef: {name: creds, key: pin}}}
  - {name: OVERWRITTEN, value: plain}
  - {name: GONE, valueFrom: {secretKeyRef: {name: creds, key: missing, optional: true}}}`), deployment("proxy", `
containers:
- name: proxy
  image: nginx
  env: [{name: MODE, value: fast}]`)))

	db := []string{"GREETING", "NESTED", "SEC_pin", "SEC_user", "URL"}
	assert.Equal(t, map[string][]string{
		"db-0":           db,
		"db-0-init-prep": {"PIN"},
		"db-1":           db,
		"db-1-init-prep": {"PIN"},
		"web":            {"GONE", "OVERWRITTEN"},
	}, r.SecretEnv)
}
