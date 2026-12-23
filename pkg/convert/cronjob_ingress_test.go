// Copyright © 2026 TeaChart Authors

package convert

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCronJobWithIngress(t *testing.T) {
	service := func(name string) string {
		return serviceManifest(name, "type: NodePort\nselector: {app: "+name+"}\nports: [{port: 80, nodePort: 30080}]")
	}
	docs := []string{
		withAnnotation(workloadManifest("batch/v1", "Job", "migrate", "", simpleTask), "helm.sh/hook", "pre-install"),
		webAndAPIWorkloads(),
		cronJobManifest("nightly", "schedule: '@daily'", "", `
initContainers: [{name: fill, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}]
containers:
- name: task
  image: busybox
  ports: [{containerPort: 80}]
  readinessProbe: {tcpSocket: {port: 80}}
  volumeMounts: [{name: data, mountPath: /data}]
volumes: [{name: data, emptyDir: {}}]`),
		service("nightly"),
		inNamespace("other", cronJobManifest("web", "schedule: '@daily'", "", simpleTask)),
		inNamespace("other", serviceManifest("web", "selector: {app: web}\nports: [{port: 80}]")),
		inNamespace("other", ingressDoc("foreign", "", ingressRules(ingressRule("other.test", ingressPath("/", "Prefix", "web"))))),
		ingressDoc("demo", "", ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web"), ingressPath("/task", "Prefix", "nightly")))),
	}

	r := convertIngress(t, Options{}, docs...)
	assertAnswers(t, r, "http", map[string]string{"a.test/": "web:8080", "a.test/task": "503", "other.test/": "503"})
	skipped := messagesOf(r, WarningSkip)
	assert.Contains(t, skipped, "skipped 2 Service resource(s) whose selector matches no workload: nightly, web")
	assert.Contains(t, skipped, "Ingress demo: a.test/task will return 503: no workload matches the selector of Service nightly")
	assert.Contains(t, skipped, "Ingress other/foreign: other.test/ will return 503: no workload matches the selector of Service web")
	for _, name := range []string{"nightly", "nightly-init-fill", "nightly-scheduler", "web-cronjob", "web-scheduler"} {
		require.Contains(t, r.Project.Services, name)
		assert.Empty(t, r.Project.Services[name].Ports, name)
		assert.Empty(t, r.Project.Services[name].Networks, name)
	}
	proxy := r.Project.Services[r.IngressService]
	assert.Empty(t, proxy.DependsOn)
	assert.Empty(t, proxy.Profiles)
	assert.False(t, mountsSocket(proxy))
	assert.Equal(t, []string{"migrate"}, slices.Collect(maps.Keys(r.Project.Services["nightly-scheduler"].DependsOn)))
	assert.Equal(t, "nightly-data", schedulerEnv(t, r, "nightly-scheduler")["RUN_VOLUMES"])

	without := convertManifest(t, joinDocs(docs...))
	assert.Empty(t, without.IngressService)
	assert.Contains(t, messagesOf(without, WarningSkip), "skipped 2 Ingress resource(s): demo, foreign"+ingressSkipHint)
	for name, svc := range without.Project.Services {
		assert.Equal(t, svc, r.Project.Services[name], name)
	}
	assert.Len(t, r.Project.Services, len(without.Project.Services)+1)
	assert.ElementsMatch(t, manifestNames(without), manifestNames(r))
}

func TestCronJobAndIngressNames(t *testing.T) {
	ingress := ingressDoc("demo", "", ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web"))))
	mount := "image: busybox, volumeMounts: [{name: ingress-data, mountPath: /data}]}"
	r := convertIngress(t, Options{}, webAndAPIWorkloads(), ingress,
		cronJobManifest("teachart", "schedule: '@daily'", "", "initContainers:\n- {name: fill, "+mount+"\ncontainers:\n- {name: task, "+mount+"\nvolumes: [{name: ingress-data, emptyDir: {}}]"),
		cronJobManifest("teachart-ingress", "schedule: '@daily'", "", simpleTask),
		deployment("teachart-ingress-scheduler", "containers:\n- {name: c, image: nginx}"))
	assert.ElementsMatch(t, []string{"web", "api", "teachart", "teachart-init-fill", "teachart-scheduler",
		"teachart-ingress", "teachart-ingress-scheduler", "teachart-ingress-scheduler-1", "teachart-ingress-1"}, slices.Collect(maps.Keys(r.Project.Services)))
	assert.Equal(t, "teachart-ingress-1", r.IngressService)
	assert.Equal(t, ingressImage, r.Project.Services["teachart-ingress-1"].Image)
	assert.Equal(t, "busybox", r.Project.Services["teachart-ingress"].Image)
	assert.Equal(t, "nginx", r.Project.Services["teachart-ingress-scheduler"].Image)
	assert.Equal(t, "teachart-ingress", schedulerEnv(t, r, "teachart-ingress-scheduler-1")["MAIN_SERVICES"])

	proxyData := volumeSources(r.Project.Services["teachart-ingress-1"])["/data"]
	taskData := volumeSources(r.Project.Services["teachart"])["/data"]
	assert.Equal(t, ingressVolumeName, taskData)
	assert.NotEqual(t, proxyData, taskData)
	assert.Equal(t, taskData, schedulerEnv(t, r, "teachart-scheduler")["RUN_VOLUMES"])
}

func TestCronJobAndIngressSecret(t *testing.T) {
	certificate, key := testCertificate(t, "a.test", time.Hour)
	ingress := ingressDoc("demo", "", "tls: [{hosts: [a.test], secretName: cert}]\n"+ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web"))))
	task := "containers:\n- {name: task, image: busybox, envFrom: [{secretRef: {name: cert}}]}"
	secret := strings.Replace(tlsSecretDoc("cert", certificate, key), "\ndata:", "\nstringData: {note: private}\ndata:", 1)
	for name, tc := range map[string]struct {
		docs      []string
		manifests []string
		saved     bool
		files     []string
	}{
		"Ingress": {nil, []string{"Ingress/demo"}, false, []string{"caddy.json", "tls-0-note", "tls-0-tls.crt", "tls-0-tls.key"}},
		"both": {[]string{cronJobManifest("nightly", "schedule: '@daily'", "", task)},
			[]string{"CronJob/nightly", "Ingress/demo", "Secret/cert"}, true, []string{"caddy.json", "tls-0-tls.crt", "tls-0-tls.key"}},
		"unsupported CronJob": {[]string{cronJobManifest("nightly", "schedule: '@every 1h'", "", task)},
			[]string{"CronJob/nightly", "Ingress/demo", "Secret/cert"}, true, []string{"caddy.json", "tls-0-tls.crt", "tls-0-tls.key"}},
		"CronJob with another Secret": {[]string{inNamespace("other", cronJobManifest("nightly", "schedule: '@daily'", "", task)), inNamespace("other", strings.Replace(secret, "private", "changed", 1))},
			[]string{"CronJob/nightly", "Ingress/demo", "Secret/cert"}, false, []string{"caddy.json", "tls-0-note", "tls-0-tls.crt", "tls-0-tls.key"}},
		"CronJob with an equal Secret": {[]string{inNamespace("other", cronJobManifest("nightly", "schedule: '@daily'", "", task)), cronJobManifest("daily", "schedule: '@daily'", "", task), inNamespace("other", secret)},
			[]string{"CronJob/nightly", "CronJob/daily", "Ingress/demo", "Secret/cert"}, true, []string{"caddy.json", "tls-0-tls.crt", "tls-0-tls.key"}},
		"CronJob without its own Secret": {[]string{inNamespace("other", cronJobManifest("nightly", "schedule: '@daily'", "", task)), cronJobManifest("daily", "schedule: '@daily'", "", task)},
			[]string{"CronJob/nightly", "CronJob/daily", "Ingress/demo", "Secret/cert"}, true, []string{"caddy.json", "tls-0-tls.crt", "tls-0-tls.key"}},
	} {
		t.Run(name, func(t *testing.T) {
			docs := append([]string{webAndAPIWorkloads(), ingress, secret}, tc.docs...)
			for range 2 {
				r := convertIngress(t, Options{}, docs...)
				assert.ElementsMatch(t, tc.manifests, manifestNames(r))
				assert.Equal(t, tc.files, sortedKeys(proxyFiles(r)))
				proxy := r.Project.Services[r.IngressService]
				assert.Len(t, proxy.Secrets, 2)
				entries := proxy.Extensions[kubeKey].(map[string]any)["tlsSecrets"].([]any)
				require.Len(t, entries, 1)
				entry := entries[0].(map[string]any)
				assert.Len(t, entry["data"], len(tc.files)-1)
				if tc.saved {
					assert.Equal(t, true, entry["manifest"])
				} else {
					assert.NotContains(t, entry, "manifest")
				}
				slices.Reverse(docs)
			}
		})
	}
}
