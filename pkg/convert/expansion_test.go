package convert

import (
	"fmt"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExpandReplicaEnvironment(t *testing.T) {
	r := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "postgres", "replicas: 3\nserviceName: peers", `
containers:
- name: postgres
  image: postgres
  command: ["$(BIN)", "$(REPMGR_NODE_NETWORK_NAME)"]
  args: ["--listen=$(LISTEN)", "--node=$(MY_POD_NAME)"]
  env:
  - {name: MY_POD_NAME, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: REPMGR_NAMESPACE, valueFrom: {fieldRef: {fieldPath: metadata.namespace}}}
  - {name: REPMGR_NODE_NETWORK_NAME, value: '$(MY_POD_NAME).peers.$(REPMGR_NAMESPACE).svc.cluster.local'}
  - {name: NODE, value: 'postgres://$(REPMGR_NODE_NETWORK_NAME):5432'}
  - {name: POD_IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
  - {name: LISTEN, value: '$(POD_IP):5432'}
  - {name: BIN, value: postgres}`))
	require.Len(t, r.Project.Services, 3)
	for i := range 3 {
		name := fmt.Sprintf("postgres-%d", i)
		svc := r.Project.Services[name]
		fqdn := name + ".peers.default.svc.cluster.local"
		listen := svc.Networks["default"].Ipv4Address + ":5432"
		assert.Equal(t, "postgres://"+fqdn+":5432", *svc.Environment["NODE"])
		assert.Equal(t, listen, *svc.Environment["LISTEN"])
		assert.Equal(t, types.ShellCommand{"postgres", fqdn}, svc.Entrypoint)
		assert.Equal(t, types.ShellCommand{"--listen=" + listen, "--node=" + name}, svc.Command)
	}
}

func TestExpandEnvironmentInDeclarationOrder(t *testing.T) {
	r := convertManifest(t, joinDocs(`apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {host: db, raw: '$(HOST)'}`, `apiVersion: v1
kind: Secret
metadata: {name: settings}
stringData: {port: '5432'}`, deployment("web", `
initContainers:
- name: prep
  image: busybox
  env: [{name: HOST, value: init}]
  args: ['$(HOST)', '$(PORT)']
containers:
- name: web
  image: nginx
  envFrom: [{prefix: CFG_, configMapRef: {name: settings}}]
  env:
  - {name: EARLY, value: '$(HOST)'}
  - {name: HOST, valueFrom: {configMapKeyRef: {name: settings, key: host}}}
  - {name: PORT, valueFrom: {secretKeyRef: {name: settings, key: port}}}
  - {name: EMPTY, value: ''}
  - {name: URL, value: '$(HOST)$(EMPTY):$(PORT)/$(CFG_host)/$(CFG_raw)/$(EARLY)'}
  - {name: HOST, value: '$(HOST)-new'}
  args: ['$(HOST)', '$(URL)']`)))
	assert.Empty(t, r.Warnings)
	assert.Equal(t, types.ShellCommand{"init", "$(PORT)"}, r.Project.Services["web-init-prep"].Command)
	web := r.Project.Services["web"]
	assert.Equal(t, "$(HOST)", *web.Environment["EARLY"])
	assert.Equal(t, types.ShellCommand{"db-new", "db:5432/db/$(HOST)/$(HOST)"}, web.Command)
}

func TestExpansionSurvivesComposeInterpolation(t *testing.T) {
	r := convertManifest(t, deployment("web", `
containers:
- name: web
  image: nginx
  env:
  - {name: HOST, value: db}
  - {name: TEXT, value: '$$(HOST) $(MISSING) $HOST ${HOST} $$$$(HOST) $(HOST) $'}
  command: ['$(TEXT)', '$$(HOST)']
  args: ['$(MISSING)', '$(TEXT)', '$HOST', '$(unterminated']`))
	content, err := r.MarshalYAML()
	require.NoError(t, err)
	assert.Contains(t, string(content), `$$(HOST) $$(MISSING) $$HOST $${HOST} $$$$(HOST) db $$`)
	project, err := loader.LoadWithContext(t.Context(), types.ConfigDetails{
		WorkingDir:  t.TempDir(),
		ConfigFiles: []types.ConfigFile{{Filename: ComposeFileName, Content: content}},
		Environment: types.Mapping{"HOST": "unexpected"},
	})
	require.NoError(t, err)
	web := project.Services["web"]
	const literal = `$(HOST) $(MISSING) $HOST ${HOST} $$(HOST) db $`
	assert.Equal(t, literal, *web.Environment["TEXT"])
	assert.Equal(t, types.ShellCommand{literal, "$(HOST)"}, web.Entrypoint)
	assert.Equal(t, types.ShellCommand{"$(MISSING)", literal, "$HOST", "$(unterminated"}, web.Command)
}
