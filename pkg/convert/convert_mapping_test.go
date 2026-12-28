// Copyright © 2024 TeaChart Authors

package convert

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const settingsConfigMap = `apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data:
  LEVEL: debug
  app.conf: "listen 80"
  other.conf: "x"
`

const credentialsSecret = `apiVersion: v1
kind: Secret
metadata: {name: creds}
data:
  password: czNjcjN0
stringData:
  token: plain-token
`

func TestConvertContainerSettings(t *testing.T) {
	runConvertCases(t, []convertCase{
		{
			name: "env from ConfigMap and Secret references is resolved to plaintext",
			manifest: joinDocs(settingsConfigMap, credentialsSecret, deployment("web", `
containers:
- name: web
  image: nginx
  envFrom:
  - configMapRef: {name: settings}
    prefix: CM_
  - secretRef: {name: creds}
  env:
  - name: LEVEL_COPY
    valueFrom: {configMapKeyRef: {name: settings, key: LEVEL}}
  - name: PASS
    valueFrom: {secretKeyRef: {name: creds, key: password}}
`)),
			want: `
services:
  web:
    image: nginx
    deploy: {replicas: 1}
    environment:
      CM_LEVEL: debug
      CM_app.conf: listen 80
      CM_other.conf: x
      password: s3cr3t
      token: plain-token
      LEVEL_COPY: debug
      PASS: s3cr3t
`,
			wantWarnings: []string{},
		},
		{
			name: "missing reference is skipped with a warning",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx
  env:
  - name: X
    valueFrom: {secretKeyRef: {name: absent, key: k}}
`),
			want: `
services:
  web: {image: nginx, deploy: {replicas: 1}}
`,
			wantWarnings: []string{"skip: skipped environment of service web: Secret absent is not part of the rendered manifests"},
		},
		{
			name: "resource limits and requests",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx
  resources:
    limits: {cpu: 500m, memory: 128Mi}
    requests: {cpu: "2", memory: 64Mi}
`),
			want: `
services:
  web:
    image: nginx
    deploy:
      replicas: 1
      resources:
        limits: {cpus: 0.5, memory: "134217728"}
        reservations: {cpus: 2, memory: "67108864"}
`,
		},
		{
			name: "exec liveness probe becomes healthcheck",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx
  livenessProbe:
    exec: {command: [cat, /tmp/healthy]}
    periodSeconds: 5
    timeoutSeconds: 2
    failureThreshold: 4
    initialDelaySeconds: 10
`),
			want: `
services:
  web:
    image: nginx
    deploy: {replicas: 1}
    healthcheck:
      test: [CMD, cat, /tmp/healthy]
      interval: 5s
      timeout: 2s
      retries: 4
      start_period: 10s
`,
		},
		{
			name: "grpc liveness probes are skipped",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx
  livenessProbe: {grpc: {port: 80}}
`),
			want: `
services:
  web: {image: nginx, deploy: {replicas: 1}}
`,
			wantWarnings: []string{
				"skip: skipped grpc livenessProbe of service web: only exec, httpGet and tcpSocket probes are converted",
			},
		},
	})
}

const webAndWorker = `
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
        ports: [{name: http, containerPort: 8080}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: worker}
spec:
  selector: {matchLabels: {app: worker}}
  template:
    metadata: {labels: {app: worker}}
    spec:
      containers:
      - {name: worker, image: worker}
`

func serviceManifest(name, extraSpec string) string {
	return "apiVersion: v1\nkind: Service\nmetadata: {name: " + name + "}\nspec:\n" + indent(extraSpec, 2) + "\n"
}

func inNamespace(namespace, manifest string) string {
	return strings.NewReplacer("metadata: {", "metadata: {namespace: "+namespace+", ", "metadata:\n  name", "metadata:\n  namespace: "+namespace+"\n  name").Replace(manifest)
}

func TestConvertServices(t *testing.T) {
	aliases := func(name, namespace string) string {
		return "[" + name + ", " + name + "." + namespace + ", " + name + "." + namespace + ".svc, " + name + "." + namespace + ".svc.cluster.local]"
	}
	runConvertCases(t, []convertCase{
		{
			name: "container names that end with another container name",
			manifest: joinDocs(
				deployment("web", "containers:\n- {name: web-api, image: first, ports: [{containerPort: 1000}]}\n- {name: api, image: second, ports: [{containerPort: 2000}]}"),
				serviceManifest("web", "type: LoadBalancer\nselector: {app: web}\nports: [{port: 80, targetPort: 2000}]")),
			want: `
services:
  web-web-api: {image: first, ports: null}
  web-api:
    image: second
    ports:
    - {mode: ingress, target: 2000, published: "80", protocol: tcp}
`,
			wantWarnings: []string{"notice: Service web: port 80 -> targetPort 2000; other containers must connect to the targetPort because compose aliases cannot remap ports"},
		},
		{
			name: "Services select workloads of their own namespace",
			manifest: joinDocs(
				inNamespace("prod", deployment("web", "containers:\n- {name: c, image: first}")),
				inNamespace("other", strings.ReplaceAll(deployment("backup", "containers:\n- {name: c, image: second}"), "app: backup", "app: web")),
				serviceManifest("web", "type: LoadBalancer\nselector: {app: web}\nports: [{port: 80}]"),
				inNamespace("other", serviceManifest("standby", "type: LoadBalancer\nselector: {app: web}\nports: [{port: 81}]"))),
			opts: Options{Namespace: "prod"},
			want: `
services:
  web:
    image: first
    networks: {default: {aliases: ` + aliases("web", "prod") + `}}
    ports: [{mode: ingress, target: 80, published: "80", protocol: tcp}]
  backup:
    image: second
    networks: {default: {aliases: ` + aliases("standby", "other") + `}}
    ports: [{mode: ingress, target: 81, published: "81", protocol: tcp}]
`,
			wantWarnings: []string{},
		},
		{
			name: "NodePort publishes the nodePort to the named targetPort and adds aliases",
			manifest: joinDocs(webAndWorker, serviceManifest("web", `
type: NodePort
selector: {app: web}
ports: [{port: 80, targetPort: http, nodePort: 30080}]
`)),
			want: `
services:
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web", "default") + `
    ports:
    - {mode: ingress, target: 8080, published: "30080", protocol: tcp}
  worker: {image: worker}
`,
			wantWarnings: []string{"notice: Service web: port 80 -> targetPort 8080; other containers must connect to the targetPort because compose aliases cannot remap ports"},
		},
		{
			name: "LoadBalancer without nodePort publishes the service port",
			manifest: joinDocs(webAndWorker, serviceManifest("web", `
type: LoadBalancer
selector: {app: web}
ports: [{port: 8080}]
`)),
			opts: Options{Namespace: "prod"},
			want: `
services:
  worker: {image: worker}
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web", "prod") + `
    ports:
    - {mode: ingress, target: 8080, published: "8080", protocol: tcp}
`,
			wantWarnings: []string{},
		},
		{
			name: "ClusterIP is not published",
			manifest: joinDocs(webAndWorker, serviceManifest("web", `
selector: {app: web}
ports: [{port: 8080, targetPort: 8080}]
`)),
			want: `
services:
  worker: {image: worker}
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web", "default") + `
`,
			wantWarnings: []string{},
		},
		{
			name: "ClusterIP with different port is not published and gets a notice",
			manifest: joinDocs(webAndWorker, serviceManifest("web", `
type: ClusterIP
selector: {app: web}
ports: [{port: 80, targetPort: 8080}]
`)),
			want: `
services:
  worker: {image: worker}
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web", "default") + `
`,
			wantWarnings: []string{"notice: Service web: port 80 -> targetPort 8080; other containers must connect to the targetPort because compose aliases cannot remap ports"},
		},
		{
			name: "publish-all publishes ClusterIP as port:targetPort",
			manifest: joinDocs(webAndWorker, serviceManifest("web", `
selector: {app: web}
ports: [{port: 80, targetPort: 8080}]
`)),
			opts: Options{PublishAll: true},
			want: `
services:
  worker: {image: worker}
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web", "default") + `
    ports:
    - {mode: ingress, target: 8080, published: "80", protocol: tcp}
`,
		},
		{
			name: "headless service only adds aliases",
			manifest: joinDocs(webAndWorker, serviceManifest("web-headless", `
clusterIP: None
selector: {app: web}
ports: [{port: 8080}]
`)),
			opts: Options{PublishAll: true},
			want: `
services:
  worker: {image: worker}
  web:
    image: nginx
    networks:
      default:
        aliases: ` + aliases("web-headless", "default") + `
`,
			wantWarnings: []string{},
		},
		{
			name: "selector matching nothing is skipped",
			manifest: joinDocs(webAndWorker,
				serviceManifest("ghost", "selector: {app: ghost}\nports: [{port: 80}]"),
				serviceManifest("selectorless", "ports: [{port: 80}]")),
			want: `
services:
  worker: {image: worker}
  web: {image: nginx}
`,
			wantWarnings: []string{"skip: skipped 2 Service resource(s) whose selector matches no workload: ghost, selectorless"},
		},
		{
			name: "same host port on several services is a conflict",
			manifest: joinDocs(webAndWorker,
				serviceManifest("web", "type: NodePort\nselector: {app: web}\nports: [{port: 80, targetPort: 8080, nodePort: 30000}]"),
				serviceManifest("worker", "type: NodePort\nselector: {app: worker}\nports: [{port: 80, targetPort: 9000, nodePort: 30000}]")),
			want: `
services:
  web:
    ports:
    - {mode: ingress, target: 8080, published: "30000", protocol: tcp}
  worker:
    ports:
    - {mode: ingress, target: 9000, published: "30000", protocol: tcp}
`,
			wantWarnings: []string{
				"notice: Service web: port 80 -> targetPort 8080; other containers must connect to the targetPort because compose aliases cannot remap ports",
				"notice: Service worker: port 80 -> targetPort 9000; other containers must connect to the targetPort because compose aliases cannot remap ports",
				"conflict: host port 30000/tcp is published by several services: web, worker",
			},
		},
	})
}

func TestConvertServicePublishesOnContainerDeclaringThePort(t *testing.T) {
	manifest := joinDocs(
		deployment("app", `
containers:
- {name: api, image: api}
- name: proxy
  image: proxy
  ports: [{name: front, containerPort: 8443}]
`),
		serviceManifest("app", "type: NodePort\nselector: {app: app}\nports: [{port: 443, targetPort: front}]"))
	runConvertCases(t, []convertCase{{
		name:     "named port is resolved through containerPort names",
		manifest: manifest,
		want: `
services:
  app-api:
    networks:
      default:
        aliases: [app, app.default, app.default.svc, app.default.svc.cluster.local]
  app-proxy:
    ports:
    - {mode: ingress, target: 8443, published: "443", protocol: tcp}
    networks:
      default:
        aliases: [app, app.default, app.default.svc, app.default.svc.cluster.local]
`,
	}})
}

func TestConvertVolumes(t *testing.T) {
	runConvertCases(t, []convertCase{
		{
			name: "ConfigMap volume mounts one directory",
			manifest: joinDocs(settingsConfigMap, deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts: [{name: conf, mountPath: /etc/app}]
volumes:
- {name: conf, configMap: {name: settings}}
`)),
			want: `
services:
  web:
    volumes:
    - {type: bind, source: ./files/configmap-settings, target: /etc/app, read_only: true, bind: {}}
`,
		},
		{
			name: "ConfigMap subPath mounts only that key at the mount path",
			manifest: joinDocs(settingsConfigMap, deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts: [{name: conf, mountPath: /etc/nginx/nginx.conf, subPath: app.conf}]
volumes:
- {name: conf, configMap: {name: settings}}
`)),
			want: `
services:
  web:
    configs:
    - {source: configmap-settings-app.conf, target: /etc/nginx/nginx.conf}
configs:
  configmap-settings-app.conf: {file: ./files/configmap-settings/app.conf}
`,
		},
		{
			name: "ConfigMap items select keys and rename files",
			manifest: joinDocs(settingsConfigMap, deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts: [{name: conf, mountPath: /etc/app}]
volumes:
- name: conf
  configMap:
    name: settings
    items: [{key: app.conf, path: renamed.conf}]
`)),
			want: `
services:
  web:
    volumes:
    - {type: bind, source: ./files/configmap-settings-1c547a96, target: /etc/app, read_only: true, bind: {}}
`,
		},
		{
			name: "Secret volume mounts one directory",
			manifest: joinDocs(credentialsSecret, deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts: [{name: sec, mountPath: /run/secrets/app}]
volumes:
- {name: sec, secret: {secretName: creds}}
`)),
			want: `
services:
  web:
    volumes:
    - {type: bind, source: ./files/secret-creds, target: /run/secrets/app, read_only: true, bind: {}}
`,
		},
		{
			name: "PVC, emptyDir, memory emptyDir and hostPath",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: data, mountPath: /data}
  - {name: scratch, mountPath: /scratch}
  - {name: ram, mountPath: /ram}
  - {name: host, mountPath: /host}
volumes:
- {name: data, persistentVolumeClaim: {claimName: web-data}}
- {name: scratch, emptyDir: {}}
- {name: ram, emptyDir: {medium: Memory}}
- {name: host, hostPath: {path: /var/log/web}}
`),
			want: `
services:
  web:
    volumes:
    - {type: volume, source: web-data, target: /data, volume: {}}
    - {type: volume, target: /scratch, volume: {}}
    - {type: tmpfs, target: /ram, tmpfs: {mode: 1023}}
    - {type: bind, source: /var/log/web, target: /host, bind: {}}
volumes:
  web-data: {x-kubernetes: {claim: {namespace: default, name: web-data}}}
`,
		},
		{
			name: "emptyDir shared with an init container becomes a named volume",
			manifest: deployment("web", `
initContainers:
- name: prepare
  image: busybox
  volumeMounts: [{name: shared, mountPath: /out}]
containers:
- name: web
  image: nginx
  volumeMounts: [{name: shared, mountPath: /in}]
volumes:
- {name: shared, emptyDir: {}}
`),
			want: `
services:
  web:
    volumes:
    - {type: volume, source: web-shared, target: /in, volume: {}}
  web-init-prepare:
    volumes:
    - {type: volume, source: web-shared, target: /out, volume: {}}
volumes:
  web-shared: {x-kubernetes: {emptyDir: true}}
`,
		},
		{
			name: "volume claim templates of different StatefulSets get unique volume names",
			manifest: joinDocs(
				workloadManifest("apps/v1", "StatefulSet", "a", "serviceName: a\nvolumeClaimTemplates:\n- metadata: {name: data}", "containers:\n- {name: c, image: i, volumeMounts: [{name: data, mountPath: /d}]}"),
				workloadManifest("apps/v1", "StatefulSet", "b", "serviceName: b\nvolumeClaimTemplates:\n- metadata: {name: data}", "containers:\n- {name: c, image: i, volumeMounts: [{name: data, mountPath: /d}]}")),
			want: `
volumes:
  data: {x-kubernetes: {}}
  data-b: {x-kubernetes: {}}
`,
		},
	})
}

func TestConvertSkipsUnsupportedResources(t *testing.T) {
	ingress := "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: demo-web}\nspec: {}\n"
	ingress2 := "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: demo-api}\nspec: {}\n"
	account := "apiVersion: v1\nkind: ServiceAccount\nmetadata: {name: demo}\n"
	testPod := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: demo-test\n  annotations: {helm.sh/hook: test}\nspec:\n  containers: [{name: t, image: t}]\n"
	hookConfigMap := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: hooked\n  annotations: {helm.sh/hook: pre-delete}\n"

	result, err := Convert([]Input{
		{Name: "chart/templates/ingress.yaml", Content: joinDocs(ingress, ingress2, account)},
		{Name: "chart/templates/hooks.yaml", Content: joinDocs(testPod, hookConfigMap)},
		{Name: "chart/templates/tests/connection.yaml", Content: "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: probe}\n"},
		{Name: "chart/templates/web.yaml", Content: deployment("web", "containers:\n- {name: web, image: nginx}")},
	}, Options{ProjectName: "demo"})
	require.NoError(t, err)

	assert.Equal(t, []string{
		"skip: skipped 2 Ingress resource(s): demo-api, demo-web; use --ingress to serve them through a local reverse proxy",
		"skip: skipped 1 ServiceAccount resource(s): demo",
		"skip: skipped 1 pre-delete hook resource(s): hooked",
		"skip: skipped 2 test hook resource(s): demo-test, probe",
	}, warningStrings(result.Warnings))
	assert.Len(t, result.Skipped(), 4)
	assert.Len(t, result.Project.Services, 1)
}

func TestConvertRenamesDuplicateServiceNames(t *testing.T) {
	manifest := joinDocs(
		deployment("web", "containers:\n- {name: c, image: first}"),
		workloadManifest("apps/v1", "StatefulSet", "web", "serviceName: web", "containers:\n- {name: c, image: second}"))
	runConvertCases(t, []convertCase{{
		name:     "second workload gets the kind suffix",
		manifest: manifest,
		want: `
services:
  web: {image: first, deploy: {replicas: 1}}
  web-statefulset: {image: second}
`,
		wantWarnings: []string{"notice: StatefulSet web has the same name as another workload; its service is named web-statefulset"},
	}})
}

func TestConvertIsDeterministic(t *testing.T) {
	manifest := joinDocs(settingsConfigMap, credentialsSecret, webAndWorker,
		serviceManifest("web", "type: NodePort\nselector: {app: web}\nports: [{port: 80, targetPort: http}]"))
	var first []byte
	for i := 0; i < 5; i++ {
		result, err := Convert([]Input{{Name: "a.yaml", Content: manifest}}, Options{ProjectName: "demo"})
		require.NoError(t, err)
		content, err := result.MarshalYAML()
		require.NoError(t, err)
		if first == nil {
			first = content
			continue
		}
		assert.Equal(t, string(first), string(content))
	}
}

func TestConvertRejectsInvalidResult(t *testing.T) {
	_, err := Convert([]Input{{Name: "a.yaml", Content: deployment("broken", "containers:\n- {name: c, image: \"\"}")}}, Options{ProjectName: "demo"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broken")
}

func TestConvertRejectsNonKubernetesDocuments(t *testing.T) {
	for name, content := range map[string]string{
		"compose file": "services:\n  web:\n    image: nginx\n",
		"scalar":       "just text",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Convert([]Input{{Name: "chart/templates/x.yaml", Content: content}}, Options{ProjectName: "demo"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "maybe wrong --chart-type?")
			assert.Contains(t, err.Error(), "chart/templates/x.yaml")
		})
	}
}

func TestConvertExpandsLists(t *testing.T) {
	list := "apiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: Pod\n  metadata: {name: p}\n  spec:\n    containers: [{name: c, image: i}]\n"
	result, err := Convert([]Input{{Name: "list.yaml", Content: list}}, Options{ProjectName: "demo"})
	require.NoError(t, err)
	assert.Contains(t, result.Project.Services, "p")
}

func TestWriteCreatesRelativeFilesWithSecretMode(t *testing.T) {
	manifest := joinDocs(settingsConfigMap, credentialsSecret, deployment("web", `
containers:
- name: web
  image: nginx
  volumeMounts:
  - {name: conf, mountPath: /etc/app}
  - {name: sec, mountPath: /run/secrets/app}
volumes:
- {name: conf, configMap: {name: settings}}
- {name: sec, secret: {secretName: creds}}
`))
	result, err := Convert([]Input{{Name: "a.yaml", Content: manifest}}, Options{ProjectName: "demo", NoSymlinks: true})
	require.NoError(t, err)

	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, result.Write(dir))

	composeContent, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	require.NoError(t, err)
	got := parseYAML(t, string(composeContent))
	assert.Equal(t, map[string]any{"file": "./files/secret-creds/password"}, got["secrets"].(map[string]any)["secret-creds-password"])
	assert.Equal(t, map[string]any{"file": "./files/configmap-settings/app.conf"}, got["configs"].(map[string]any)["configmap-settings-app.conf"])

	password, err := os.ReadFile(filepath.Join(dir, "files", "secret-creds", "password"))
	require.NoError(t, err)
	assert.Equal(t, "s3cr3t", string(password))
	token, err := os.ReadFile(filepath.Join(dir, "files", "secret-creds", "token"))
	require.NoError(t, err)
	assert.Equal(t, "plain-token", string(token))
	appConf, err := os.ReadFile(filepath.Join(dir, "files", "configmap-settings", "app.conf"))
	require.NoError(t, err)
	assert.Equal(t, "listen 80", string(appConf))

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "files", "secret-creds", "password"))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		info, err = os.Stat(filepath.Join(dir, "files", "configmap-settings", "app.conf"))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}
}
