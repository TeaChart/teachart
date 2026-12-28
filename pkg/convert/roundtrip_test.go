package convert

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func reloadCompose(t *testing.T, r *Result) *types.Project {
	t.Helper()
	data, err := r.MarshalYAML()
	require.NoError(t, err)
	project, err := loader.LoadWithContext(t.Context(), types.ConfigDetails{
		WorkingDir: t.TempDir(), ConfigFiles: []types.ConfigFile{{Filename: ComposeFileName, Content: data}},
		Environment: types.Mapping{},
	})
	require.NoError(t, err)
	return project
}

func TestPodGroupsSeparateSameNamedWorkloads(t *testing.T) {
	const pod = `containers:
- {name: server, image: nginx}
- {name: sidecar, image: busybox}`
	web := deployment("api", pod)
	agent := workloadManifest("apps/v1", "DaemonSet", "api", "", pod)
	other := `apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: staging}
spec:
  template:
    spec:
      containers: [{name: server, image: nginx}]`
	project := reloadCompose(t, convertManifest(t, joinDocs(web, agent, other)))
	groups := map[string]map[int]string{}
	for name, svc := range project.Services {
		ext := svc.Extensions[kubeKey].(map[string]any)
		container := ext["container"].(map[string]any)
		id := container["pod"].(string)
		index := container["index"].(int)
		if groups[id] == nil {
			groups[id] = map[int]string{}
		}
		require.NotContains(t, groups[id], index)
		groups[id][index] = name
	}
	assert.Equal(t, map[string]map[int]string{
		"default/Deployment/api": {0: "api-server", 1: "api-sidecar"},
		"default/DaemonSet/api":  {0: "api-daemonset-server", 1: "api-daemonset-sidecar"},
		"staging/Deployment/api": {0: "api"},
	}, groups)
}

func TestOriginalContainerExpressions(t *testing.T) {
	const pod = `initContainers:
- name: prep
  image: busybox
  command: ['$(BIN)']
  args: [start]
  env: [{name: BIN, value: setup}]
containers:
- name: db
  image: postgres
  command: [run]
  args: ['--node=$(NODE)']
  env:
  - {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: NODE, value: '$(POD).peers'}
  - {name: STATIC, value: constant}
  ports: [{name: db, containerPort: 5432, protocol: TCP}]
- name: metrics
  image: busybox
  env: [{name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}]
- name: proxy
  image: busybox
  env: [{name: STATIC, value: fixed}]
  ports: [{name: signal, containerPort: 9000, protocol: SCTP}]`
	r := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "pg", "replicas: 2\nserviceName: peers", pod))
	project := reloadCompose(t, r)
	for i := range 2 {
		name := fmt.Sprintf("pg-%d", i)
		podID := fmt.Sprintf("default/StatefulSet/pg/%d", i)
		for suffix, want := range map[string]string{
			"-init-prep": `command: ['$(BIN)']
args: [start]
ports: []
env: [{name: BIN, value: setup}]`,
			"-db": `pod: ` + podID + `
index: 0
command: [run]
primary: true
args: ['--node=$(NODE)']
env:
- {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
- {name: NODE, value: '$(POD).peers'}
- {name: STATIC, value: constant}
ports: [{name: db, containerPort: 5432, protocol: TCP}]`,
			"-metrics": `pod: ` + podID + `
index: 1
ports: []
env: [{name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}]`,
			"-proxy": `pod: ` + podID + `
index: 2
ports: [{name: signal, containerPort: 9000, protocol: SCTP}]`,
		} {
			ext := project.Services[name+suffix].Extensions[kubeKey].(map[string]any)
			assert.Equal(t, parseYAML(t, want), ext["container"], name+suffix)
		}
		assert.Equal(t, types.ShellCommand{"--node=" + name + ".peers"}, project.Services[name+"-db"].Command)
	}
}

func TestInheritedLiteralsAndOriginalEnvironment(t *testing.T) {
	const settings = `apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {REGION: east, HOST: example, STAGE: old, TEXT: '$(HOST)', PRICE: '$$5 $$(HOST)'}`
	const overrides = `apiVersion: v1
kind: ConfigMap
metadata: {name: overrides}
data: {STAGE: live}`
	const secret = `apiVersion: v1
kind: Secret
metadata: {name: extra}
stringData: {ZONE: primary}`
	const pod = `containers:
- name: app
  image: busybox
  envFrom:
  - configMapRef: {name: settings}
  - configMapRef: {name: overrides}
  - secretRef: {name: extra}
    prefix: APP_
  env:
  - {name: POD_NAME, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: ADDRESS, value: '$(REGION)'}
  - {name: ENDPOINT, value: '$(REGION)-$(POD_NAME)'}
  - {name: REGION, value: west}
  - {name: COPY, value: '$(TEXT) $(PRICE) $$(HOST)'}
  - {name: REGION, value: '$(REGION)-final'}`
	r := convertManifest(t, joinDocs(settings, overrides, secret, workloadManifest("apps/v1", "Deployment", "app", "replicas: 2", pod)))
	project := reloadCompose(t, r)
	for i, name := range []string{"app-0", "app-1"} {
		svc := project.Services[name]
		assert.Equal(t, "east", *svc.Environment["ADDRESS"])
		assert.Equal(t, "east-"+name, *svc.Environment["ENDPOINT"])
		assert.Equal(t, "west-final", *svc.Environment["REGION"])
		assert.Equal(t, "$(HOST)", *svc.Environment["TEXT"])
		assert.Equal(t, "$(HOST) $$5 $$(HOST) $(HOST)", *svc.Environment["COPY"])
		assert.Equal(t, "live", *svc.Environment["STAGE"])
		ext := svc.Extensions[kubeKey].(map[string]any)
		assert.Equal(t, parseYAML(t, `ports: []
pod: default/Deployment/app/`+fmt.Sprint(i)+`
index: 0
primary: true
envFrom:
- {name: HOST, value: example}
- {name: PRICE, value: '$$5 $$(HOST)'}
- {name: REGION, value: east}
- {name: STAGE, value: live}
- {name: TEXT, value: '$(HOST)'}
- {name: APP_ZONE, value: primary}
env:
- {name: POD_NAME, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
- {name: ADDRESS, value: '$(REGION)'}
- {name: ENDPOINT, value: '$(REGION)-$(POD_NAME)'}
- {name: REGION, value: west}
- {name: COPY, value: '$(TEXT) $(PRICE) $$(HOST)'}
- {name: REGION, value: '$(REGION)-final'}`), ext["container"])
	}
}

func TestEnvFromWithoutExpressions(t *testing.T) {
	const settings = `apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {REGION: east, TEXT: '$(REGION) $$'}`
	const pod = `initContainers:
- name: prep
  image: busybox
  envFrom: &sources [{configMapRef: {name: settings}}]
containers:
- name: web
  image: nginx
  envFrom: *sources
- name: agent
  image: busybox
  envFrom: *sources
  env: [{name: REGION, value: west}]`
	project := reloadCompose(t, convertManifest(t, joinDocs(settings, deployment("app", pod))))
	for i, name := range []string{"app-web", "app-agent", "app-init-prep"} {
		ext := project.Services[name].Extensions[kubeKey].(map[string]any)
		container := ext["container"].(map[string]any)
		assert.NotContains(t, container, "env")
		assert.Equal(t, []any{map[string]any{"name": "REGION", "value": "east"}, map[string]any{"name": "TEXT", "value": "$(REGION) $$"}}, container["envFrom"])
		if name == "app-init-prep" {
			assert.NotContains(t, container, "pod")
			assert.NotContains(t, container, "index")
		} else {
			assert.Equal(t, "default/Deployment/app", container["pod"])
			assert.Equal(t, i, container["index"])
		}
	}
}

func TestContainerEnvResolvesKeyReferencesInOrder(t *testing.T) {
	const config = `apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {text: '$(HOST) $$'}`
	const secret = `apiVersion: v1
kind: Secret
metadata: {name: extra}
stringData: {text: '$A $$(HOST)'}`
	const pod = `containers:
- name: app
  image: busybox
  env:
  - {name: HOST, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
  - {name: TEXT, valueFrom: {configMapKeyRef: {name: settings, key: text}}}
  - {name: COPY, value: '$(TEXT)'}
  - {name: TEXT, valueFrom: {secretKeyRef: {name: extra, key: text}}}
  - {name: SKIP, valueFrom: {secretKeyRef: {name: missing, key: text, optional: true}}}
  - {name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}`
	project := reloadCompose(t, convertManifest(t, joinDocs(config, secret, deployment("web", pod))))
	svc := project.Services["web"]
	assert.Equal(t, "$(HOST) $$", *svc.Environment["COPY"])
	assert.Equal(t, "$A $$(HOST)", *svc.Environment["TEXT"])
	ext := svc.Extensions[kubeKey].(map[string]any)
	assert.Equal(t, parseYAML(t, `pod: default/Deployment/web
index: 0
primary: true
ports: []
env:
- {name: HOST, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
- {name: TEXT, value: '$$(HOST) $$$$'}
- {name: COPY, value: '$(TEXT)'}
- {name: TEXT, value: '$$A $$$$(HOST)'}
- {name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}`), ext["container"])
}

func TestManifestPreservesNulls(t *testing.T) {
	const manifest = `apiVersion: example.org/v1
kind: Settings
metadata: {name: settings, creationTimestamp: null, annotations: null}
spec:
  optional: null
  values: [null, first, null, {key: null}, null]
  status: {}
status: {}`
	r := convertManifest(t, joinDocs(manifest, deployment("web", "containers: [{name: web, image: nginx}]")))
	want := parseYAML(t, `namespace: default
manifests:
- apiVersion: example.org/v1
  kind: Settings
  metadata: {name: settings, annotations: null}
  spec:
    optional: null
    values: [null, first, null, {key: null}, null]
    status: {}`)
	data, err := r.MarshalYAML()
	require.NoError(t, err)
	assert.Equal(t, want, parseYAML(t, string(data))[kubeKey])
	assert.Equal(t, want, reloadCompose(t, r).Extensions[kubeKey])
}

func TestPrimaryContainerForUndeclaredNumericTarget(t *testing.T) {
	web := deployment("web", `initContainers:
- {name: prep, image: busybox}
containers:
- {name: server, image: nginx}
- {name: agent, image: busybox}`)
	svc := serviceManifest("web", "selector: {app: web}\nports: [{port: 80, targetPort: 8080}]")
	project := reloadCompose(t, convertManifest(t, joinDocs(web, svc)))
	for _, name := range []string{"web-init-prep", "web-server", "web-agent"} {
		ext := project.Services[name].Extensions[kubeKey].(map[string]any)
		container := ext["container"].(map[string]any)
		if name == "web-server" {
			assert.Equal(t, true, container["primary"])
		} else {
			assert.NotContains(t, container, "primary")
		}
	}
}

func TestDeploymentReplicaIdentity(t *testing.T) {
	const pod = `initContainers:
- name: prep
  image: busybox
  env: &identity
  - {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
containers:
- name: app
  image: nginx
  env: *identity
  ports: [{name: http, containerPort: 8080}]
- name: sidecar
  image: busybox
  env: *identity`
	web := workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", pod)
	svc := serviceManifest("web", "selector: {app: web}\ntype: NodePort\nports: [{port: 8080, targetPort: http, nodePort: 30080}]")
	r := convertManifest(t, joinDocs(web, svc))
	require.Len(t, r.Project.Services, 6)
	project := reloadCompose(t, r)
	for _, warning := range r.Warnings {
		assert.NotEqual(t, WarningConflict, warning.Kind)
	}
	for i := range 2 {
		name := fmt.Sprintf("web-%d", i)
		assert.Contains(t, warningStrings(r.Warnings), fmt.Sprintf("notice: replica %s-app uses a random host port. Run docker compose port --index 1 %s-app 8080 to find the host port", name, name))
		app := r.Project.Services[name+"-app"]
		require.Len(t, app.Ports, 1)
		assert.Empty(t, app.Ports[0].Published)
		ip := app.Networks[defaultNetwork].Ipv4Address
		assert.NotEmpty(t, ip)
		for _, suffix := range []string{"-init-prep", "-app", "-sidecar"} {
			ext := project.Services[name+suffix].Extensions[kubeKey].(map[string]any)
			container := ext["container"].(map[string]any)
			if suffix == "-app" {
				assert.Equal(t, []any{map[string]any{"name": "http", "containerPort": 8080}}, container["ports"])
			} else {
				assert.Equal(t, []any{}, container["ports"])
			}
			env := r.Project.Services[name+suffix].Environment
			assert.Equal(t, name, *env["POD"])
			assert.Equal(t, ip, *env["IP"])
		}
	}
}

func TestDeploymentIdentityFromOneContainer(t *testing.T) {
	for _, field := range []string{"metadata.name", "status.podIP"} {
		for _, initOnly := range []bool{false, true} {
			env := "\n  env: [{name: ID, valueFrom: {fieldRef: {fieldPath: " + field + "}}}]"
			init, main := "initContainers:\n- name: prep\n  image: busybox", "\ncontainers:\n- name: web\n  image: nginx"
			suffix := ""
			if initOnly {
				init += env
				suffix = "-init-prep"
			} else {
				main += env
			}
			r := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", init+main))
			require.Len(t, r.Project.Services, 4)
			for _, name := range []string{"web-0", "web-1"} {
				want := name
				if field == "status.podIP" {
					want = r.Project.Services[name].Networks[defaultNetwork].Ipv4Address
				}
				assert.Equal(t, want, *r.Project.Services[name+suffix].Environment["ID"])
			}
		}
	}
}

func TestClaimVolumeCollisions(t *testing.T) {
	const spec = `replicas: 2
serviceName: peers
volumeClaimTemplates:
- metadata: {name: data, creationTimestamp: null}
  spec: {accessModes: [ReadWriteOnce], storageClassName: null}
  status: {}`
	const pod = `containers:
- name: db
  image: postgres
  volumeMounts: [{name: data, mountPath: /data}]
  readinessProbe: {httpGet: {port: 8080, host: null}, timeoutSeconds: null}`
	const pvc = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteMany]}`
	const account = `apiVersion: v1
kind: ServiceAccount
metadata: {name: app, creationTimestamp: null}
secrets: [{name: config, namespace: null}]
status: {}`
	shared := deployment("data-db", `initContainers:
- name: init
  image: busybox
  volumeMounts: [{name: "1", mountPath: /tmp}]
containers:
- name: app
  image: busybox
  volumeMounts:
  - {name: "1", mountPath: /tmp}
  - {name: standalone, mountPath: /standalone}
  - {name: external, mountPath: /external}
volumes:
- {name: "1", emptyDir: {}}
- {name: standalone, persistentVolumeClaim: {claimName: data}}
- {name: external, persistentVolumeClaim: {claimName: data-db-1-1}}`)
	sts := workloadManifest("apps/v1", "StatefulSet", "db", spec, pod)
	r := convertManifest(t, joinDocs(shared, sts, pvc, account))
	project := reloadCompose(t, r)
	assert.Equal(t, []string{"data", "data-db", "data-db-1", "data-db-1-1", "data-db-1-2"}, sortedKeys(project.Volumes))
	assert.Equal(t, "data-db-1", project.Services["data-db"].Volumes[0].Source)
	assert.Equal(t, "data-db-1", project.Services["data-db-init-init"].Volumes[0].Source)
	assert.Equal(t, parseYAML(t, `namespace: default
manifests:
- apiVersion: v1
  kind: ServiceAccount
  metadata: {name: app}
  secrets: [{name: config, namespace: null}]`), project.Extensions[kubeKey])
	for i, volume := range []string{"data-db", "data-db-1-2"} {
		svc := project.Services[fmt.Sprintf("db-%d", i)]
		assert.Equal(t, volume, svc.Volumes[0].Source)
		ext := svc.Extensions[kubeKey].(map[string]any)
		assert.Equal(t, parseYAML(t, `httpGet: {port: 8080, host: null}
timeoutSeconds: null`), ext["readinessProbe"])
		sts := ext["statefulSet"].(map[string]any)
		assert.Equal(t, map[string]any{"data": volume}, sts["volumes"])
		assert.Equal(t, []any{parseYAML(t, `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteOnce], storageClassName: null}`)}, sts["volumeClaimTemplates"])
	}
	reverse := convertManifest(t, joinDocs(sts, shared, pvc))
	assert.Equal(t, "data-db-1-2", reverse.Project.Services["data-db"].Volumes[0].Source)
	assert.Equal(t, "data-db-1", reverse.Project.Services["db-1"].Volumes[0].Source)
}

func TestReservedClaimNameAcrossScaleChanges(t *testing.T) {
	const pvc = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteMany]}`
	const spec = `replicas: %d
serviceName: peers
volumeClaimTemplates:
- metadata: {name: data}
  spec: {accessModes: [ReadWriteOnce]}`
	const pod = `containers:
- name: db
  image: postgres
  volumeMounts: [{name: data, mountPath: /data}]`
	for _, replicas := range []int{1, 2, 1} {
		sts := workloadManifest("apps/v1", "StatefulSet", "db", fmt.Sprintf(spec, replicas), pod)
		project := reloadCompose(t, convertManifest(t, joinDocs(sts, pvc)))
		first := "db"
		if replicas > 1 {
			first = "db-0"
			assert.Equal(t, "data-db-1", project.Services["db-1"].Volumes[0].Source)
		}
		svc := project.Services[first]
		require.Len(t, svc.Volumes, 1)
		assert.Equal(t, "data-db", svc.Volumes[0].Source)
		metadata := svc.Extensions[kubeKey].(map[string]any)["statefulSet"].(map[string]any)
		assert.Equal(t, map[string]any{"data": "data-db"}, metadata["volumes"])
	}
}

func TestExpandedClaimNamesAreUnique(t *testing.T) {
	makeSet := func(name, claim string) string {
		return workloadManifest("apps/v1", "StatefulSet", name, "replicas: 2\nserviceName: peers\nvolumeClaimTemplates:\n- metadata: {name: "+claim+"}\n  spec: {}", "containers:\n- {name: app, image: busybox, volumeMounts: [{name: "+claim+", mountPath: /data}]}")
	}
	input := joinDocs(makeSet("east-db", "data"), makeSet("db", "data-east"))
	r := convertManifest(t, input)
	assert.Len(t, r.Project.Volumes, 4)
	assert.Equal(t, "data", r.Project.Services["east-db-0"].Volumes[0].Source)
	assert.Equal(t, "data-east", r.Project.Services["db-0"].Volumes[0].Source)
	assert.Equal(t, "data-east-db-1", r.Project.Services["east-db-1"].Volumes[0].Source)
	assert.Equal(t, "data-east-db-1-1", r.Project.Services["db-1"].Volumes[0].Source)
	first, err := r.MarshalYAML()
	require.NoError(t, err)
	second, err := convertManifest(t, input).MarshalYAML()
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestExplicitMountMode(t *testing.T) {
	r := convertWithoutSymlinks(t, joinDocs(`apiVersion: v1
kind: ConfigMap
metadata: {name: cfg}
data: {run: sample}`, `apiVersion: v1
kind: Secret
metadata: {name: keys}
stringData: {run: sample}`, deployment("app", `containers:
- name: app
  image: busybox
  volumeMounts:
  - {name: cfg, mountPath: /etc/app}
  - {name: keys, mountPath: /keys}
volumes:
- name: cfg
  configMap: {name: cfg, defaultMode: 110}
- name: keys
  secret: {secretName: keys, defaultMode: 0, items: [{key: run, path: run, mode: 110}]}`)))
	dir := t.TempDir()
	require.NoError(t, r.Write(dir))
	require.Len(t, r.Files, 2)
	for _, file := range r.Files {
		assert.Equal(t, os.FileMode(0o556), file.Mode)
		_, err := os.ReadFile(filepath.Join(dir, file.Path))
		require.NoError(t, err)
	}
	app := reloadCompose(t, r).Services["app"]
	require.NotNil(t, app.Configs[0].Mode)
	require.NotNil(t, app.Secrets[0].Mode)
	assert.Equal(t, types.FileMode(110), *app.Configs[0].Mode)
	assert.Equal(t, types.FileMode(110), *app.Secrets[0].Mode)
}
