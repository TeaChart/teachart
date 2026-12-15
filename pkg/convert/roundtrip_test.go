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
		WorkingDir: t.TempDir(), ConfigFiles: []types.ConfigFile{{Filename: composeFileName, Content: data}},
		Environment: types.Mapping{},
	})
	require.NoError(t, err)
	return project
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
		for suffix, want := range map[string]string{
			"-init-prep": `command: ['$(BIN)']
args: [start]
env: [{name: BIN, value: setup}]`,
			"-db": `command: [run]
args: ['--node=$(NODE)']
env:
- {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
- {name: NODE, value: '$(POD).peers'}
- {name: STATIC, value: constant}
ports: [{name: db, containerPort: 5432, protocol: TCP}]`,
			"-metrics": `env: [{name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}]`,
			"-proxy":   `ports: [{name: signal, containerPort: 9000, protocol: SCTP}]`,
		} {
			ext := project.Services[name+suffix].Extensions[kubeKey].(map[string]any)
			assert.Equal(t, parseYAML(t, want), ext["container"], name+suffix)
		}
		assert.Equal(t, types.ShellCommand{"--node=" + name + ".peers"}, project.Services[name+"-db"].Command)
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
metadata: {name: data-db-0}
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
- {name: standalone, persistentVolumeClaim: {claimName: data-db-0}}
- {name: external, persistentVolumeClaim: {claimName: data-db-0-1}}`)
	sts := workloadManifest("apps/v1", "StatefulSet", "db", spec, pod)
	r := convertManifest(t, joinDocs(shared, sts, pvc, account))
	project := reloadCompose(t, r)
	assert.Equal(t, []string{"data-db-0", "data-db-0-1", "data-db-0-2", "data-db-1", "data-db-1-1"}, sortedKeys(project.Volumes))
	assert.Equal(t, "data-db-1", project.Services["data-db"].Volumes[0].Source)
	assert.Equal(t, "data-db-1", project.Services["data-db-init-init"].Volumes[0].Source)
	assert.Equal(t, parseYAML(t, `manifests:
- apiVersion: v1
  kind: ServiceAccount
  metadata: {name: app}
  secrets: [{name: config}]`), project.Extensions[kubeKey])
	for i, volume := range []string{"data-db-0-2", "data-db-1-1"} {
		svc := project.Services[fmt.Sprintf("db-%d", i)]
		assert.Equal(t, volume, svc.Volumes[0].Source)
		ext := svc.Extensions[kubeKey].(map[string]any)
		assert.Equal(t, parseYAML(t, `httpGet: {port: 8080}`), ext["readinessProbe"])
		sts := ext["statefulSet"].(map[string]any)
		assert.Equal(t, map[string]any{"data": volume}, sts["volumes"])
		assert.Equal(t, []any{parseYAML(t, `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteOnce]}`)}, sts["volumeClaimTemplates"])
	}
	reverse := convertManifest(t, joinDocs(sts, shared, pvc))
	assert.Equal(t, "data-db-1-1", reverse.Project.Services["data-db"].Volumes[0].Source)
	assert.Equal(t, "data-db-1", reverse.Project.Services["db-1"].Volumes[0].Source)
}

func TestExpandedClaimNamesAreUnique(t *testing.T) {
	makeSet := func(name, claim string) string {
		return workloadManifest("apps/v1", "StatefulSet", name, "replicas: 2\nserviceName: peers\nvolumeClaimTemplates:\n- metadata: {name: "+claim+"}\n  spec: {}", "containers:\n- {name: app, image: busybox, volumeMounts: [{name: "+claim+", mountPath: /data}]}")
	}
	input := joinDocs(makeSet("east-db", "data"), makeSet("db", "data-east"))
	r := convertManifest(t, input)
	assert.Len(t, r.Project.Volumes, 4)
	for i := range 2 {
		base := fmt.Sprintf("data-east-db-%d", i)
		assert.Equal(t, base, r.Project.Services[fmt.Sprintf("east-db-%d", i)].Volumes[0].Source)
		assert.Equal(t, base+"-1", r.Project.Services[fmt.Sprintf("db-%d", i)].Volumes[0].Source)
	}
	first, err := r.MarshalYAML()
	require.NoError(t, err)
	second, err := convertManifest(t, input).MarshalYAML()
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestExplicitMountMode(t *testing.T) {
	r := convertManifest(t, joinDocs(`apiVersion: v1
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
