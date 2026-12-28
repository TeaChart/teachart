package convert

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHAStatefulSet(t *testing.T) {
	input, err := os.ReadFile("testdata/ha.yaml")
	require.NoError(t, err)
	result := convertManifest(t, string(input))
	content, err := result.MarshalYAML()
	require.NoError(t, err)
	again, err := convertManifest(t, string(input)).MarshalYAML()
	require.NoError(t, err)
	require.Equal(t, string(content), string(again))
	doc := parseYAML(t, string(content))
	assert.Equal(t, parseYAML(t, `namespace: default
manifests:
- apiVersion: v1
  kind: ServiceAccount
  metadata: {name: cache, namespace: demo}
services:
- name: client
  type: NodePort
  selector: [cache-0, cache-1, cache-2]
  ports: [{port: 6379, targetPort: 6379, nodePort: 30379, protocol: TCP}]
- name: peers
  headless: true
  selector: [cache-0, cache-1, cache-2]
  ports: [{name: client, port: 6379, targetPort: client}]`), doc[kubeKey])
	require.Len(t, result.Project.Services, 4)
	assert.Equal(t, "10.213.0.0/16", result.Project.Networks["default"].Ipam.Config[0].Subnet)
	require.Len(t, result.Warnings, 1)
	for i := range 3 {
		name := fmt.Sprintf("cache-%d", i)
		svc := result.Project.Services[name]
		assert.Equal(t, name, svc.Hostname)
		assert.Equal(t, name, *svc.Environment["POD"])
		assert.Equal(t, "demo", *svc.Environment["NS"])
		network := svc.Networks["default"]
		assert.Equal(t, fmt.Sprintf("10.213.255.%d", 254-i), network.Ipv4Address)
		assert.Equal(t, network.Ipv4Address, *svc.Environment["IP"])
		for _, suffix := range []string{"", ".demo", ".demo.svc", ".demo.svc.cluster.local"} {
			for _, alias := range []string{name + ".peers", "peers", "client"} {
				assert.Contains(t, network.Aliases, alias+suffix)
			}
		}
		if i == 0 {
			assert.Equal(t, []string{"teachart-probe"}, svc.GetDependencies())
		} else {
			assert.Equal(t, "service_healthy", svc.DependsOn[fmt.Sprintf("cache-%d", i-1)].Condition)
		}
		require.Len(t, svc.Volumes, 2)
		volumeName := []string{"data", "data-cache-1", "data-cache-2"}[i]
		assert.Equal(t, volumeName, svc.Volumes[0].Source)
		volume := doc["volumes"].(map[string]any)[volumeName]
		assert.Equal(t, parseYAML(t, `x-kubernetes: {accessModes: [ReadWriteOnce], size: 2Gi, storageClassName: fast}`), volume)
		service := doc["services"].(map[string]any)[name].(map[string]any)
		want := parseYAML(t, fmt.Sprintf(`serviceAccountName: cache
container:
  pod: demo/StatefulSet/cache/%[1]d
  index: 0
  primary: true
  ports: [{name: client, containerPort: 6379}]
  env:
  - {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: NS, valueFrom: {fieldRef: {fieldPath: metadata.namespace}}}
  - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
livenessProbe: {httpGet: {path: /health, port: 8080}, timeoutSeconds: 3}
readinessProbe: {tcpSocket: {port: client}}
startupProbe: {grpc: {port: 9090}}
composeOnlyHealthcheck: true
excludeVolumes: [/.teachart-probe]
statefulSet:
  name: cache
  serviceName: peers
  replicas: 3
  ordinal: %[1]d
  podManagementPolicy: OrderedReady
  volumeClaimTemplates:
  - apiVersion: v1
    kind: PersistentVolumeClaim
    metadata: {name: data}
    spec:
      accessModes: [ReadWriteOnce]
      storageClassName: fast
      resources: {requests: {storage: 2Gi}}`, i))
		if i == 0 {
			want["statefulSet"].(map[string]any)["volumes"] = map[string]any{"data": "data"}
		}
		assert.Equal(t, want, service[kubeKey])
	}
}

func TestSkippedResourcesAndPersistentVolume(t *testing.T) {
	const claim = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: shared}
spec:
  accessModes: [ReadWriteMany]
  storageClassName: ""
  resources: {requests: {storage: 4Gi}}`
	const crd = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.example.com}
spec:
  group: example.com
  versions:
  - name: v1
    subresources: {status: {}}
    schema:
      openAPIV3Schema: {$ref: '#/definitions/widget'}`
	const first = `apiVersion: v1
kind: ServiceAccount
metadata: {name: first}`
	const second = `apiVersion: v1
kind: ServiceAccount
metadata: {name: second}`
	web := deployment("web", `containers:
- name: web
  image: nginx
  volumeMounts: [{name: data, mountPath: /data}]
volumes:
- name: data
  persistentVolumeClaim: {claimName: shared}`)
	unmatched := serviceManifest("other", "selector: {app: missing}\nports: [{port: 80}]")
	external := serviceManifest("outside", "type: ExternalName\nexternalName: db.example.com")
	r := convertManifest(t, joinDocs(web, second, first, external, unmatched, claim, crd))
	assert.Empty(t, r.Project.Networks)
	assert.Contains(t, warningStrings(r.Warnings), "skip: skipped 2 ServiceAccount resource(s): first, second")
	data, err := r.MarshalYAML()
	require.NoError(t, err)
	doc := parseYAML(t, string(data))
	assert.Equal(t, parseYAML(t, `shared: {x-kubernetes: {accessModes: [ReadWriteMany], size: 4Gi, storageClassName: "", claim: {namespace: default, name: shared}}}`), doc["volumes"])
	ext := doc[kubeKey].(map[string]any)
	assert.NotContains(t, ext, "services")
	manifests := ext["manifests"].([]any)
	require.Len(t, manifests, 5)
	for i, original := range []string{crd, unmatched, external, first, second} {
		assert.Equal(t, parseYAML(t, original), manifests[i])
	}
}

func TestExternalNameOnlyInManifests(t *testing.T) {
	external := serviceManifest("outside", "type: ExternalName\nexternalName: db.example.com")
	r := convertManifest(t, joinDocs(deployment("web", "containers: [{name: web, image: nginx}]"), external))
	assert.Equal(t, []string{"skip: skipped 1 ExternalName Service resource(s): outside"}, warningStrings(r.Warnings))
	data, err := r.MarshalYAML()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"namespace": "default", "manifests": []any{parseYAML(t, external)}}, parseYAML(t, string(data))[kubeKey])
}

func TestStatefulPolicies(t *testing.T) {
	const pod = `initContainers:
- {name: prep, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}
containers:
- name: db
  image: postgres
  volumeMounts: [{name: data, mountPath: /data}]
  livenessProbe: {exec: {command: [pg_isready]}}`
	const spec = "serviceName: peers\nvolumeClaimTemplates:\n- metadata: {name: data}\n  spec: {accessModes: [ReadWriteOnce]}\n"
	for _, policy := range []string{"", "podManagementPolicy: Parallel"} {
		r := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "db", spec+"replicas: 11\n"+policy, pod))
		require.Len(t, r.Project.Services, 22)
		assert.Equal(t, []string{"notice: StatefulSet db will start all 11 replicas in Compose, which may use substantial CPU and memory"}, warningStrings(r.Warnings))
		last := r.Project.Services["db-10"]
		assert.NotContains(t, last.Extensions[kubeKey], "livenessProbe")
		assert.Equal(t, "service_completed_successfully", last.DependsOn["db-10-init-prep"].Condition)
		init := r.Project.Services["db-10-init-prep"]
		assert.Equal(t, "data-db-10", init.Volumes[0].Source)
		for _, deps := range []string{last.DependsOn["db-9"].Condition, init.DependsOn["db-9"].Condition} {
			if policy == "" {
				assert.Equal(t, "service_healthy", deps)
			} else {
				assert.Empty(t, deps)
			}
		}
	}
}

func TestStatefulReplicaBoundary(t *testing.T) {
	const pod = `containers:
- name: db
  image: postgres
  env:
  - {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}`
	single := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "db", "serviceName: peers", pod))
	db := single.Project.Services["db"]
	assert.Empty(t, db.Hostname)
	assert.Equal(t, "db-0", *db.Environment["POD"])
	assert.Equal(t, map[string]any{"name": "db", "serviceName": "peers", "ordinal": 0, "replicas": 1}, db.Extensions[kubeKey].(map[string]any)["statefulSet"])
	ten := convertManifest(t, workloadManifest("apps/v1", "StatefulSet", "db", "serviceName: peers\nreplicas: 10", pod))
	assert.Len(t, ten.Project.Services, 10)
	assert.Empty(t, ten.Warnings)
}

func TestStatefulSetServiceName(t *testing.T) {
	const pod = "containers:\n- {name: db, image: postgres}"
	manifest := func(replicas int, field string) string {
		return workloadManifest("apps/v1", "StatefulSet", "db", fmt.Sprintf("replicas: %d\n%s", replicas, field), pod)
	}
	services := map[int][]string{1: {"db"}, 2: {"db-0", "db-1"}}

	for name, field := range map[string]string{"omitted": "", "null": "serviceName: null", "empty": `serviceName: ""`} {
		for replicas, names := range services {
			t.Run(fmt.Sprintf("%s with %d replicas", name, replicas), func(t *testing.T) {
				r := convertManifest(t, manifest(replicas, field))
				require.Len(t, r.Project.Services, replicas)
				content, err := r.MarshalYAML()
				require.NoError(t, err)
				assert.NotContains(t, string(content), "serviceName")
				for ordinal, service := range names {
					svc := r.Project.Services[service]
					assert.Equal(t, map[string]any{"name": "db", "ordinal": ordinal, "replicas": replicas}, svc.Extensions[kubeKey].(map[string]any)["statefulSet"])
					if network := svc.Networks["default"]; network != nil {
						for _, alias := range network.Aliases {
							assert.False(t, strings.HasPrefix(alias, fmt.Sprintf("db-%d.", ordinal)), alias)
						}
					}
				}
			})
		}
	}

	for replicas, names := range services {
		t.Run(fmt.Sprintf("valid with %d replicas", replicas), func(t *testing.T) {
			r := convertManifest(t, manifest(replicas, "serviceName: peers"))
			require.Len(t, r.Project.Services, replicas)
			for ordinal, service := range names {
				svc := r.Project.Services[service]
				assert.Equal(t, "peers", svc.Extensions[kubeKey].(map[string]any)["statefulSet"].(map[string]any)["serviceName"])
				if replicas > 1 {
					alias := fmt.Sprintf("db-%d.peers", ordinal)
					require.NotNil(t, svc.Networks["default"])
					assert.Subset(t, svc.Networks["default"].Aliases, []string{alias, alias + ".default", alias + ".default.svc", alias + ".default.svc.cluster.local"})
				}
			}
		})
	}

	for _, value := range []string{"db.peers", "Peers", "my_db", strings.Repeat("a", 64)} {
		for _, replicas := range []int{0, 1, 2} {
			_, err := Convert([]Input{{Name: "all.yaml", Content: manifest(replicas, "serviceName: "+value)}}, Options{ProjectName: "demo"})
			require.ErrorContains(t, err, fmt.Sprintf("StatefulSet db: spec.serviceName %q: ", value), "replicas %d", replicas)
		}
	}

	for _, hook := range []string{"test", "pre-install"} {
		t.Run(hook+" hook", func(t *testing.T) {
			r := convertManifest(t, joinDocs(deployment("web", mainContainer), withAnnotation(manifest(1, "serviceName: My_DB"), hookAnnotation, hook)))
			assert.Len(t, r.Project.Services, 1)
			assert.Contains(t, r.Project.Services, "web")
		})
	}
}

func TestZeroReplicaInitContainers(t *testing.T) {
	for kind, spec := range map[string]string{
		"Deployment":  "replicas: 0",
		"ReplicaSet":  "replicas: 0",
		"StatefulSet": "replicas: 0\nserviceName: web",
	} {
		t.Run(kind, func(t *testing.T) {
			r := convertManifest(t, workloadManifest("apps/v1", kind, "web", spec, "initContainers:\n"+prepareInit+proxySidecar+mainContainer))
			assert.Empty(t, r.Warnings)
			services := reloadCompose(t, r).Services
			require.Len(t, services, 3)
			for _, name := range []string{"web", "web-init-prepare", "web-init-proxy"} {
				require.NotNil(t, services[name].Deploy, name)
				assert.Equal(t, new(0), services[name].Deploy.Replicas, name)
				assert.Equal(t, new(0), services[name].Scale, name)
			}
			assert.Equal(t, conditionCompleted, services["web"].DependsOn["web-init-prepare"].Condition)
		})
	}
}

func TestDownwardFieldsAndPublishAll(t *testing.T) {
	const pod = `containers:
- name: web
  image: nginx
  env:
  - {name: NS, valueFrom: {fieldRef: {fieldPath: metadata.namespace}}}
  - {name: NODE, valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}
  - {name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu}}}`
	runConvertCases(t, []convertCase{{name: "scaled Deployment", manifest: joinDocs(workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", pod), serviceManifest("web", "selector: {app: web}\nports: [{port: 3000}]")), opts: Options{PublishAll: true, Namespace: "apps"}, want: `services:
  web:
    deploy: {replicas: 2}
    environment: {NS: apps}
    ports: [{mode: ingress, target: 3000, protocol: tcp}]`, wantWarnings: []string{
		"skip: skipped environment variable NODE of service web: fieldRef spec.nodeName is not supported",
		"skip: skipped environment variable CPU of service web: resourceFieldRef is not supported",
		"notice: service web uses random host ports for its replicas. Run docker compose port --index <n> web 3000 to find the host port",
	}}})
	r := convertManifest(t, workloadManifest("apps/v1", "Deployment", "web", "replicas: 2", pod+`
  - {name: POD, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
  - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}`))
	require.Len(t, r.Project.Services, 2)
	for name, svc := range r.Project.Services {
		assert.Equal(t, name, *svc.Environment["POD"])
		assert.Equal(t, 1, *svc.Deploy.Replicas)
		assert.Equal(t, svc.Networks["default"].Ipv4Address, *svc.Environment["IP"])
	}
	assert.NotEqual(t, *r.Project.Services["web-0"].Environment["IP"], *r.Project.Services["web-1"].Environment["IP"])
}
