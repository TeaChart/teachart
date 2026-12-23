// Copyright © 2026 TeaChart Authors

package convert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const webAndAPI = `apiVersion: v1
kind: Service
metadata: {name: web}
spec: {selector: {app: web}, ports: [{name: http, port: 80, targetPort: 8080}]}
---
apiVersion: v1
kind: Service
metadata: {name: api}
spec: {selector: {app: api}, ports: [{name: http, port: 80, targetPort: 9090}]}
---
`

func webAndAPIWorkloads() string {
	return webAndAPI + joinDocs(
		deployment("web", "containers:\n- {name: web, image: nginx}"),
		deployment("api", "containers:\n- {name: api, image: nginx}"))
}

func ingressDoc(name, annotations, spec string) string {
	return fmt.Sprintf("apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata:\n  name: %s\n  annotations: {%s}\nspec:\n%s\n", name, annotations, indent(spec, 2))
}

func ingressPath(path, pathType, service string) string {
	return fmt.Sprintf("{path: '%s', pathType: %s, backend: {service: {name: %s, port: {number: 80}}}}", path, pathType, service)
}

func ingressRule(host string, paths ...string) string {
	if host != "" {
		host = "host: '" + host + "', "
	}
	return fmt.Sprintf("- {%shttp: {paths: [%s]}}", host, strings.Join(paths, ", "))
}

func ingressRules(rules ...string) string { return "rules:\n" + strings.Join(rules, "\n") }

func convertIngress(t *testing.T, opts Options, docs ...string) *Result {
	t.Helper()
	opts.ProjectName, opts.Ingress = "demo", true
	r, err := Convert([]Input{{Name: "input.yaml", Content: joinDocs(docs...)}}, opts)
	require.NoError(t, err)
	return r
}

func proxyFiles(r *Result) map[string]File {
	files := map[string]File{}
	for _, file := range r.Files {
		if _, name, found := strings.Cut(strings.TrimPrefix(file.Path, "files/teachart-ingress-"), "/"); found && strings.HasPrefix(file.Path, "files/teachart-ingress-") {
			files[name] = file
		}
	}
	return files
}

type caddyMatch struct {
	Host       []string
	PathRegexp struct{ Name, Pattern string }      `json:"path_regexp"`
	VarsRegexp map[string]struct{ Pattern string } `json:"vars_regexp"`
}

type caddyHandler struct {
	Handler          string
	Routes           []caddyRoute
	StatusCode       int `json:"status_code"`
	Headers          json.RawMessage
	Transport        map[string]any
	URI              string
	PathRegexp       []struct{ Find, Replace string } `json:"path_regexp"`
	DynamicUpstreams struct {
		Sources []struct{ Name, Port string }
	} `json:"dynamic_upstreams"`
	LoadBalancing struct{ Retries int } `json:"load_balancing"`
}

type caddyRoute struct {
	Match  []caddyMatch
	Handle []caddyHandler
}

type caddyConfig struct {
	Admin struct{ Disabled bool }
	Apps  struct {
		HTTP struct {
			Servers map[string]struct {
				Listen   []string
				Routes   []caddyRoute
				Policies []struct {
					Match                struct{ SNI []string }
					CertificateSelection struct {
						Tags []string `json:"any_tag"`
					} `json:"certificate_selection"`
					DefaultSNI  string `json:"default_sni"`
					FallbackSNI string `json:"fallback_sni"`
				} `json:"tls_connection_policies"`
			}
		}
		TLS struct {
			Certificates struct {
				Automate  []string
				LoadFiles []struct {
					Certificate, Key string
					Tags             []string
				} `json:"load_files"`
			}
			Automation struct {
				Policies []struct{ Issuers []struct{ Module string } }
			}
		}
	}
}

func proxyConfig(t *testing.T, r *Result) caddyConfig {
	t.Helper()
	var config caddyConfig
	require.Contains(t, proxyFiles(r), "caddy.json")
	require.NoError(t, json.Unmarshal(proxyFiles(r)["caddy.json"].Content, &config))
	return config
}

func matchesHost(patterns []string, host string) bool {
	_, parent, _ := strings.Cut(host, ".")
	return len(patterns) == 0 || slices.Contains(patterns, host) || slices.Contains(patterns, "*."+parent)
}

// serve evaluates the subset of the Caddy configuration that the proxy uses, for an unescaped path.
func serve(t *testing.T, routes []caddyRoute, host, uriPath string) []caddyHandler {
	t.Helper()
	// Caddy cleans the path for path_regexp, but not for vars_regexp.
	cleaned := path.Clean(uriPath)
	if cleaned != "/" && strings.HasSuffix(uriPath, "/") {
		cleaned += "/"
	}
	for _, route := range routes {
		if len(route.Match) > 0 {
			match := route.Match[0]
			if !matchesHost(match.Host, host) || !regexp.MustCompile(match.PathRegexp.Pattern).MatchString(cleaned) {
				continue
			}
			if vars, ok := match.VarsRegexp["{http.request.uri.path}"]; ok && !regexp.MustCompile(vars.Pattern).MatchString(uriPath) {
				continue
			}
		}
		if route.Handle[0].Handler == "subroute" {
			return serve(t, route.Handle[0].Routes, host, uriPath)
		}
		return route.Handle
	}
	t.Fatalf("no route for %s%s", host, uriPath)
	return nil
}

// answer returns the backends, or the status if the proxy answers itself.
func answer(t *testing.T, r *Result, server, host, path string) string {
	t.Helper()
	handlers := serve(t, proxyConfig(t, r).Apps.HTTP.Servers[server].Routes, host, path)
	last := handlers[len(handlers)-1]
	if last.Handler == "static_response" {
		return fmt.Sprint(last.StatusCode)
	}
	var backends []string
	for _, source := range last.DynamicUpstreams.Sources {
		backends = append(backends, source.Name+":"+source.Port)
	}
	return strings.Join(backends, " ")
}

func assertAnswers(t *testing.T, r *Result, server string, want map[string]string) {
	t.Helper()
	for _, url := range sortedKeys(want) {
		host, path, _ := strings.Cut(url, "/")
		assert.Equal(t, want[url], answer(t, r, server, host, "/"+path), "%s %s", server, url)
	}
}

func messagesOf(r *Result, kind WarningKind) []string {
	messages := []string{}
	for _, w := range r.Warnings {
		if w.Kind == kind {
			messages = append(messages, w.Message)
		}
	}
	return messages
}

func TestConvertIngressProxy(t *testing.T) {
	manifest := joinDocs(webAndAPIWorkloads(), ingressDoc("demo", "", ingressRules(
		ingressRule("b.test", ingressPath("/", "Prefix", "api")),
		ingressRule("a.test", ingressPath("/", "Prefix", "web")))))
	plain, err := Convert([]Input{{Name: "input.yaml", Content: manifest}}, Options{ProjectName: "demo", PublishAll: true, IngressHTTPPort: 8080})
	require.NoError(t, err)
	assert.Empty(t, plain.IngressService)
	assert.Equal(t, []string{"skipped 1 Ingress resource(s): demo; use --ingress to serve them through a local reverse proxy"}, messagesOf(plain, WarningSkip))
	assert.Equal(t, []string{"api", "web"}, plain.Project.ServiceNames())
	assert.Empty(t, plain.Files)
	assert.Empty(t, plain.Project.Volumes)

	r := convertIngress(t, Options{PublishAll: true, IngressHTTPPort: 8080}, manifest)
	assert.Equal(t, "teachart-ingress", r.IngressService)
	assert.NotContains(t, r.ServiceIdentities, r.IngressService)
	assert.Empty(t, r.Skipped())
	assert.Contains(t, messagesOf(r, WarningNotice), "the Ingresses are available at http://a.test:8080, http://b.test:8080. Their host names must resolve to this machine, for example through the hosts file, which teachart does not change")
	p := reloadCompose(t, r)
	assert.Equal(t, []string{"api", "teachart-ingress", "web"}, p.ServiceNames())
	for name, svc := range plain.Project.Services {
		assert.Equal(t, svc, r.Project.Services[name])
	}
	assert.Equal(t, plain.Project.Extensions, r.Project.Extensions)
	proxy := p.Services["teachart-ingress"]
	assert.Equal(t, map[string]any{"composeOnly": true}, proxy.Extensions[kubeKey])
	require.Len(t, proxy.Ports, 1)
	assert.Equal(t, "8080", proxy.Ports[0].Published)
	assert.EqualValues(t, 80, proxy.Ports[0].Target)
	assert.True(t, proxyConfig(t, r).Admin.Disabled)

	unused := convertIngress(t, Options{}, webAndAPIWorkloads(), ingressDoc("empty", "", "ingressClassName: nginx"))
	assert.Empty(t, unused.IngressService)
	assert.Equal(t, []string{"api", "web"}, unused.Project.ServiceNames())
	assert.Contains(t, messagesOf(unused, WarningNotice), "--ingress has no effect: the chart has no usable networking.k8s.io/v1 Ingress")
	assert.Empty(t, unused.Skipped())

	old := convertIngress(t, Options{}, manifest, "apiVersion: networking.k8s.io/v1beta1\nkind: Ingress\nmetadata: {name: old}\nspec: {}")
	assert.Equal(t, []string{"skipped 1 Ingress resource(s): old"}, messagesOf(old, WarningSkip))
	assert.Len(t, old.Project.Extensions[kubeKey].(map[string]any)["manifests"], 2)

	conflict := convertIngress(t, Options{PublishAll: true}, manifest)
	assert.Equal(t, []string{"host port 80/tcp is published by several services: api, teachart-ingress, web"}, messagesOf(conflict, WarningConflict))

	taken := convertIngress(t, Options{}, manifest, deployment("teachart-ingress", "containers:\n- {name: c, image: nginx}"))
	assert.Equal(t, "teachart-ingress-1", taken.IngressService)
}

func TestIngressProxyFiles(t *testing.T) {
	crt, key := testCertificate(t, "a.test", time.Hour)
	otherCrt, otherKey := testCertificate(t, "a.test", time.Hour)
	job := withAnnotation(workloadManifest("batch/v1", "Job", "setup", "", "restartPolicy: Never\ncontainers:\n- {name: setup, image: nginx}"), "helm.sh/hook", "pre-install")
	convert := func(path, crt, key string) *Result {
		return convertIngress(t, Options{}, webAndAPIWorkloads(), job, tlsSecretDoc("cert", crt, key),
			ingressDoc("demo", "", "tls: [{hosts: [a.test], secretName: cert}]\n"+ingressRules(ingressRule("a.test", ingressPath(path, "Prefix", "web")))))
	}
	sources := func(r *Result) []string {
		p := reloadCompose(t, r)
		svc := p.Services["teachart-ingress"]
		require.Len(t, svc.Configs, 1)
		require.Len(t, svc.Secrets, 2)
		return []string{p.Configs[svc.Configs[0].Source].File, p.Secrets[svc.Secrets[0].Source].File, p.Secrets[svc.Secrets[1].Source].File}
	}
	first := convert("/", crt, key)
	again := convert("/", crt, key)
	firstFiles, err := first.OutputFiles()
	require.NoError(t, err)
	againFiles, err := again.OutputFiles()
	require.NoError(t, err)
	assert.Equal(t, firstFiles, againFiles)
	for _, changed := range []*Result{convert("/other", crt, key), convert("/", otherCrt, otherKey)} {
		for i, source := range sources(changed) {
			assert.NotEqual(t, sources(first)[i], source)
		}
		assert.NotEqual(t, first.Project.Services["teachart-ingress"].Configs, changed.Project.Services["teachart-ingress"].Configs)
	}

	assert.Empty(t, first.Project.Services["teachart-ingress"].DependsOn)
	assert.Contains(t, first.Project.Services["web"].DependsOn, "setup")
	for name, svc := range first.Project.Services {
		assert.NotContains(t, svc.DependsOn, "teachart-ingress", name)
	}
}

func TestIngressRouting(t *testing.T) {
	const web, api = "web:8080", "api:9090"
	r := convertIngress(t, Options{}, webAndAPIWorkloads(), ingressDoc("demo", "", ingressRules(
		ingressRule("a.test",
			ingressPath("/", "Prefix", "web"),
			ingressPath("/foo", "Prefix", "api"),
			ingressPath("/foo", "Exact", "web"),
			ingressPath("/foo/bar/", "Prefix", "web"),
			ingressPath("/impl", "ImplementationSpecific", "api"),
			ingressPath("/v1.0/(x)+{http.request.method}", "Prefix", "api")),
		ingressRule("*.w.test", ingressPath("/only", "Prefix", "web")),
		ingressRule("exact.w.test", ingressPath("/", "Prefix", "api")),
		ingressRule("", ingressPath("/any", "Exact", "web")))))
	assertAnswers(t, r, "http", map[string]string{
		"a.test/":          web,
		"a.test/foo":       web,
		"a.test/foo/":      api,
		"a.test/foo/x":     api,
		"a.test/foobar":    web,
		"a.test/FOO/x":     web,
		"a.test/foo/bar":   web,
		"a.test/foo/bar/x": web,
		"a.test/foo/barx":  api,
		"a.test/impl/x":    api,
		"a.test/implx":     web,
		"a.test/v1.0/(x)+{http.request.method}/y": api,
		"a.test/v1x0/(x)+{http.request.method}":   web,
		"a.test/v1.0/xx":                          web,
		"one.w.test/only":                         web,
		"one.w.test/other":                        "404",
		"two.one.w.test/only":                     "404",
		"exact.w.test/only":                       api,
		"other.test/any":                          web,
		"other.test/any/x":                        "404",
	})
	assert.Empty(t, r.Skipped())

	r = convertIngress(t, Options{}, webAndAPIWorkloads(),
		ingressDoc("b", "", "defaultBackend: {service: {name: web, port: {number: 80}}}\n"+ingressRules(ingressRule("a.test", ingressPath("/x/", "Prefix", "web"), ingressPath("/x", "Exact", "web")))),
		ingressDoc("a", "", "defaultBackend: {service: {name: api, port: {name: http}}}\n"+ingressRules(ingressRule("a.test", ingressPath("/x", "ImplementationSpecific", "api")))))
	assertAnswers(t, r, "http", map[string]string{"a.test/x": web, "a.test/x/y": api, "a.test/none": api, "other.test/": api})
	assert.Equal(t, []string{
		"several Ingresses have a default backend: a, b; only that of a is used",
		"Ingress a and Ingress b both define path /x of host a.test; only that of a is used",
	}, messagesOf(r, WarningConflict))

	r = convertIngress(t, Options{}, webAndAPIWorkloads(), ingressDoc("demo", "", ingressRules(
		ingressRule("{http.request.host}", ingressPath("/", "Prefix", "web")),
		ingressRule("a.test", ingressPath("/", "Prefix", "web")))))
	assert.Equal(t, []string{`skipped the rules of Ingress demo for host "{http.request.host}": Kubernetes does not accept this host name`}, messagesOf(r, WarningSkip))
	assert.NotContains(t, string(proxyFiles(r)["caddy.json"].Content), `"{http.request.host}"`)
}

func TestIngressAmbiguousRequests(t *testing.T) {
	const web, api = "web:8080", "api:9090"
	r := convertIngress(t, Options{}, webAndAPIWorkloads(),
		ingressDoc("public", "nginx.ingress.kubernetes.io/use-regex: \"true\"", ingressRules(
			ingressRule("a.test", ingressPath("/", "Prefix", "web")))),
		ingressDoc("private", "nginx.ingress.kubernetes.io/whitelist-source-range: 10.0.0.0/8", ingressRules(
			ingressRule("a.test", ingressPath("/admin/", "ImplementationSpecific", "api"), ingressPath("/private/(.*)", "ImplementationSpecific", "api")))),
		ingressDoc("plain", "", "tls: [{hosts: [tls.test, \"*.tls.test\"]}]\n"+ingressRules(
			ingressRule("b.test", ingressPath("/", "Prefix", "web"), ingressPath("/exact/", "Exact", "api")),
			ingressRule("*.w.test", ingressPath("/", "Prefix", "api")),
			ingressRule("tls.test", ingressPath("/", "Prefix", "api")),
			ingressRule("*.tls.test", ingressPath("/", "Prefix", "api")),
			ingressRule("", ingressPath("/", "Prefix", "web")))))
	want := map[string]string{
		"a.test/admin/":        "503",
		"a.test//admin/":       "503",
		"a.test/admin//":       "503",
		"a.test/private//x":    "503",
		"a.test/admin":         web,
		"a.test/.well-known/x": web,
		"a.test/a../..b/...":   web,
		"b.test/exact/":        api,
		"b.test//exact//":      api,
		"b.test/exact":         web,
		"b.test/%2e":           web,
		"a.test./admin/":       "503",
		"b.test./exact/":       api,
		"one.w.test./":         api,
		"w.test./":             web,
	}
	for _, path := range []string{
		"/.", "/..", "/admin/.", "/admin/./", "/admin/x/..", "/admin/x/../", "/private/x/..", "/exact/.", "/x/../exact/",
		"/../admin/", "/../../admin/", "//../admin/", "/x//../admin/", `/x\..\admin/`, `/admin/x\..`, `/admin/.\`, `/\..`,
	} {
		want["a.test"+path], want["b.test"+path], want["other.test"+path] = "400", "400", "400"
	}
	assertAnswers(t, r, "http", want)
	assert.Equal(t, "400", answer(t, r, "http", "a.test", ""))
	assert.Equal(t, "400", answer(t, r, "http", "a.test", "*"))

	for _, host := range []string{"tls.test.", "one.tls.test."} {
		assert.Equal(t, "308", answer(t, r, "http", host, "/"), host)
	}
	assertAnswers(t, r, "https", map[string]string{
		"tls.test./": api, "one.tls.test./": api, "b.test./": "404", "tls.test/x/.": "400",
	})
}

func TestIngressBackends(t *testing.T) {
	service := func(name, app, extra string) string {
		return fmt.Sprintf("apiVersion: v1\nkind: Service\nmetadata: {name: %s}\nspec: {selector: {app: %s}, %s}", name, app, extra)
	}
	backend := func(path, service, port string) string {
		return fmt.Sprintf("{path: %s, pathType: Prefix, backend: {service: {name: %s, port: {%s}}}}", path, service, port)
	}
	r := convertIngress(t, Options{},
		workloadManifest("apps/v1", "Deployment", "pod", "replicas: 3", "containers:\n- {name: app, image: nginx, ports: [{name: http, containerPort: 8080}]}\n- {name: side, image: nginx, ports: [{name: metrics, containerPort: 9100}]}"),
		workloadManifest("apps/v1", "StatefulSet", "db", "serviceName: db\nreplicas: 2", "containers:\n- {name: db, image: nginx, ports: [{containerPort: 5000}]}"),
		deployment("shadow", "containers:\n- {name: c, image: nginx}"),
		service("pod", "pod", "ports: [{name: web, port: 80, targetPort: http}, {name: metrics, port: 81, targetPort: metrics}, {port: 82, targetPort: 7000}, {port: 83, targetPort: absent}, {port: 84, protocol: UDP}]"),
		deployment("suffix", "containers:\n- {name: web-api, image: nginx, ports: [{containerPort: 1000}]}\n- {name: api, image: nginx, ports: [{containerPort: 2000}]}"),
		service("suffix", "suffix", "ports: [{port: 80, targetPort: 2000}]"),
		inNamespace("other", deployment("foreign", "containers:\n- {name: c, image: nginx}")),
		service("foreign", "foreign", "ports: [{port: 80}]"),
		inNamespace("other", serviceManifest("foreign", "selector: {app: foreign}\nports: [{port: 80}]")),
		inNamespace("other", ingressDoc("demo", "", ingressRules(ingressRule("other.test", backend("/", "foreign", "number: 80"), backend("/pod", "pod", "number: 80"))))),
		service("db", "db", "clusterIP: None, ports: [{port: 80, targetPort: 5000}]"),
		service("shadow", "db", "ports: [{port: 80, targetPort: 5000}]"),
		service("real", "shadow", "ports: [{port: 80}]"),
		service("lonely", "nothing", "ports: [{port: 80}]"),
		"apiVersion: v1\nkind: Service\nmetadata: {name: external}\nspec: {type: ExternalName, externalName: example.org}",
		ingressDoc("demo", "", ingressRules(ingressRule("a.test",
			backend("/", "pod", "number: 80"), backend("/named", "pod", "name: metrics"), backend("/undeclared", "pod", "number: 82"),
			backend("/db", "db", "number: 80"), backend("/real", "real", "number: 80"),
			backend("/suffix", "suffix", "number: 80"), backend("/foreign", "foreign", "number: 80"),
			backend("/absent", "pod", "number: 83"), backend("/udp", "pod", "number: 84"), backend("/port", "pod", "name: nope"),
			backend("/lonely", "lonely", "number: 80"), backend("/external", "external", "number: 80"),
			backend("/missing", "missing", "number: 80"), backend("/missing2", "missing", "number: 80"),
			"{path: /resource, pathType: Prefix, backend: {resource: {kind: Bucket, name: files}}}"))))

	alias := ""
	for _, name := range r.Project.Services["shadow"].Networks["default"].Aliases {
		if strings.HasPrefix(name, "teachart-ingress-") {
			alias = name
		}
	}
	require.NotEmpty(t, alias)
	assertAnswers(t, r, "http", map[string]string{
		"a.test/":           "pod-app:8080",
		"a.test/named":      "pod-side:9100",
		"a.test/undeclared": "pod-app:7000 pod-side:7000",
		"a.test/db":         "db-0:5000 db-1:5000",
		"a.test/real":       alias + ":80",
		"a.test/suffix":     "suffix-api:2000",
		"a.test/foreign":    "503",
		"other.test/":       "foreign:80",
		"other.test/pod":    "503",
		"a.test/absent":     "503",
		"a.test/udp":        "503",
		"a.test/port":       "503",
		"a.test/lonely":     "503",
		"a.test/external":   "503",
		"a.test/missing/x":  "503",
		"a.test/missing2":   "503",
		"a.test/resource":   "503",
	})
	retries := func(path string) int {
		return serve(t, proxyConfig(t, r).Apps.HTTP.Servers["http"].Routes, "a.test", path)[0].LoadBalancing.Retries
	}
	assert.GreaterOrEqual(t, retries("/"), 3)
	assert.GreaterOrEqual(t, retries("/undeclared"), 100)
	var warnings []string
	for _, message := range messagesOf(r, WarningSkip) {
		if strings.HasPrefix(message, "Ingress ") {
			warnings = append(warnings, message)
		}
	}
	assert.ElementsMatch(t, []string{
		"Ingress demo: a.test/absent will return 503: no workload of Service pod declares its targetPort absent",
		"Ingress demo: a.test/udp will return 503: there is no TCP port 84 in Service pod",
		"Ingress demo: a.test/port will return 503: there is no TCP port nope in Service pod",
		"Ingress demo: a.test/lonely will return 503: no workload matches the selector of Service lonely",
		"Ingress demo: a.test/external will return 503: the proxy cannot use Service external, which is a hook or of type ExternalName",
		"Ingress demo: a.test/missing, a.test/missing2 will return 503: the rendered manifests have no Service missing",
		"Ingress demo: a.test/resource will return 503: resource backend Bucket files is not supported",
		"Ingress demo: a.test/foreign will return 503: no workload matches the selector of Service foreign",
		"Ingress other/demo: other.test/pod will return 503: the rendered manifests have no Service pod",
	}, warnings)
	assert.Len(t, r.Skipped(), len(warnings)+3)
}

func testCertificate(t *testing.T, host string, validity time.Duration) (certificate, key string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(validity)}
	if host != "" {
		template.Subject = pkix.Name{CommonName: host}
		template.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

func tlsSecretDoc(name, crt, key string) string {
	encode := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("apiVersion: v1\nkind: Secret\nmetadata: {name: %s}\ntype: kubernetes.io/tls\ndata: {tls.crt: %s, tls.key: %s}", name, encode([]byte(crt)), encode([]byte(key)))
}

func TestIngressTLS(t *testing.T) {
	validCrt, validKey := testCertificate(t, "valid.test", time.Hour)
	expiredCrt, expiredKey := testCertificate(t, "expired.test", -time.Hour)
	wildCrt, wildKey := testCertificate(t, "*.wild.test", time.Hour)
	namelessCrt, namelessKey := testCertificate(t, "", time.Hour)
	hosts := []string{"valid.test", "other.test", "expired.test", "broken.test", "nameless.test", "missing.test", "unnamed.test", "one.wild.test", "plain.test"}
	var rules []string
	for _, host := range hosts {
		rules = append(rules, ingressRule(host, ingressPath("/", "Prefix", "web")))
	}
	r := convertIngress(t, Options{IngressHTTPPort: 8080, IngressHTTPSPort: 8443}, webAndAPIWorkloads(),
		tlsSecretDoc("valid", validCrt, validKey), tlsSecretDoc("expired", expiredCrt, expiredKey), tlsSecretDoc("broken", validCrt, expiredKey),
		tlsSecretDoc("wild", wildCrt, wildKey), tlsSecretDoc("nameless", namelessCrt, namelessKey),
		ingressDoc("demo", "", `tls:
- {hosts: [valid.test, other.test], secretName: valid}
- {hosts: [expired.test], secretName: expired}
- {hosts: [broken.test], secretName: broken}
- {hosts: [nameless.test], secretName: nameless}
- {hosts: [missing.test], secretName: missing}
- {hosts: [unnamed.test]}
- {hosts: ['*.wild.test'], secretName: wild}
`+ingressRules(rules...)))
	assert.Empty(t, r.Skipped())
	notices := messagesOf(r, WarningNotice)
	for _, want := range []string{
		"the certificate of Secret valid is used for other.test, but does not include that name",
		"the certificate of Secret expired is used, but expired on " + time.Now().Add(-time.Hour).UTC().Format(time.DateOnly),
		"the proxy uses a self-signed certificate for broken.test: Secret broken has no valid certificate and key",
		"the proxy uses a self-signed certificate for nameless.test: Secret nameless has no valid certificate and key",
		"the proxy uses a self-signed certificate for missing.test: Secret missing is not part of the rendered manifests",
		"the proxy uses a self-signed certificate for unnamed.test: the Ingress names no Secret",
	} {
		assert.Contains(t, notices, want)
	}
	addresses := notices[len(notices)-1]
	assert.Contains(t, addresses, "https://valid.test:8443")
	assert.Contains(t, addresses, "http://plain.test:8080")

	files := proxyFiles(r)
	config := proxyConfig(t, r)
	served := map[string]string{}
	for _, loaded := range config.Apps.TLS.Certificates.LoadFiles {
		served[loaded.Tags[0]] = string(files[strings.TrimPrefix(loaded.Certificate, "/run/secrets/teachart-ingress/")].Content)
		assert.Contains(t, files, strings.TrimPrefix(loaded.Key, "/run/secrets/teachart-ingress/"))
	}
	chosen := func(host string) string {
		for _, policy := range config.Apps.HTTP.Servers["https"].Policies {
			if matchesHost(policy.Match.SNI, host) {
				if tags := policy.CertificateSelection.Tags; len(tags) > 0 {
					return served[tags[0]]
				}
				return "generated"
			}
		}
		return ""
	}
	for host, want := range map[string]string{
		"valid.test": validCrt, "other.test": validCrt, "expired.test": expiredCrt, "one.wild.test": wildCrt,
		"broken.test": "generated", "nameless.test": "generated", "missing.test": "generated", "unnamed.test": "generated",
	} {
		assert.Equal(t, want, chosen(host), host)
	}
	assert.ElementsMatch(t, []string{"localhost", "broken.test", "nameless.test", "missing.test", "unnamed.test"}, config.Apps.TLS.Certificates.Automate)
	require.Len(t, config.Apps.TLS.Automation.Policies, 1)
	assert.Equal(t, "internal", config.Apps.TLS.Automation.Policies[0].Issuers[0].Module)
	assertAnswers(t, r, "http", map[string]string{"valid.test/": "308", "plain.test/": "web:8080"})
	assertAnswers(t, r, "https", map[string]string{"valid.test/": "web:8080", "plain.test/": "404", "unknown.test/": "404"})

	compose, err := r.MarshalYAML()
	require.NoError(t, err)
	assert.NotContains(t, string(compose), "PRIVATE KEY")
	assert.NotContains(t, string(compose), base64.StdEncoding.EncodeToString([]byte(validKey)))
	keys := 0
	for name, file := range files {
		if strings.HasSuffix(name, "tls.key") {
			keys++
			assert.Equal(t, os.FileMode(0o600), file.Mode)
		}
	}
	assert.Equal(t, 5, keys)
	assert.Len(t, r.Project.Services["teachart-ingress"].Ports, 2)

	any := convertIngress(t, Options{}, webAndAPIWorkloads(), ingressDoc("any", "", "tls: [{}]\n"+ingressRules(ingressRule("", ingressPath("/", "Prefix", "web")))),
		ingressDoc("plain", "", ingressRules(ingressRule("plain.test", ingressPath("/", "Prefix", "api")))))
	assertAnswers(t, any, "https", map[string]string{"localhost/": "web:8080", "10.0.0.1/": "web:8080", "plain.test/": "404"})
	policies := proxyConfig(t, any).Apps.HTTP.Servers["https"].Policies
	assert.Equal(t, "localhost", policies[len(policies)-1].DefaultSNI)
	assert.Equal(t, "localhost", policies[len(policies)-1].FallbackSNI)

	hostless := convertIngress(t, Options{}, webAndAPIWorkloads(), ingressDoc("demo", "", "tls: [{hosts: [named.test]}]\n"+ingressRules(ingressRule("", ingressPath("/", "Prefix", "web")))))
	assertAnswers(t, hostless, "https", map[string]string{"named.test/": "web:8080", "other.test/": "404"})
	assertAnswers(t, hostless, "http", map[string]string{"named.test/": "308", "other.test/": "web:8080"})

	_, err = Convert([]Input{{Name: "input.yaml", Content: joinDocs(webAndAPIWorkloads(), ingressDoc("demo", "", "tls: [{}]\n"+ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web")))))}},
		Options{ProjectName: "demo", Ingress: true, IngressHTTPPort: 443})
	require.EqualError(t, err, "--ingress-http-port and --ingress-https-port must differ, both are 443")
}

// rewritten follows the handlers in front of the backend, starting with an escaped path.
func rewritten(t *testing.T, r *Result, host, path string) string {
	t.Helper()
	unescape := func(text string) string {
		result, err := url.PathUnescape(text)
		require.NoError(t, err)
		return result
	}
	replace := func(handler caddyHandler, path string) string {
		require.Equal(t, "rewrite", handler.Handler)
		for _, step := range handler.PathRegexp {
			// Caddy removes the backslashes in front of braces.
			path = regexp.MustCompile(step.Find).ReplaceAllString(path, strings.NewReplacer(`\{`, "{", `\}`, "}").Replace(step.Replace))
		}
		return path
	}
	handlers := serve(t, proxyConfig(t, r).Apps.HTTP.Servers["http"].Routes, host, unescape(path))
	require.Len(t, handlers, 3)
	path = unescape(replace(handlers[0], path))
	last := serve(t, handlers[1].Routes, host, path)[0]
	if last.Handler == "static_response" {
		return fmt.Sprint(last.StatusCode)
	}
	target, _, _ := strings.Cut(last.URI, "?")
	for i, group := range regexp.MustCompile(handlers[1].Routes[0].Match[0].PathRegexp.Pattern).FindStringSubmatch(path) {
		target = strings.ReplaceAll(target, fmt.Sprintf("{http.regexp.rewrite.%d}", i), group)
	}
	path = replace(last, (&url.URL{Path: unescape(target)}).EscapedPath())
	if regexp.MustCompile(handlers[1].Routes[2].Match[0].VarsRegexp["{http.request.uri.path}"].Pattern).MatchString(unescape(path)) {
		return fmt.Sprint(handlers[1].Routes[2].Handle[0].StatusCode)
	}
	return path
}

func TestIngressClientCertificates(t *testing.T) {
	const annotation = "nginx.ingress.kubernetes.io/auth-tls-secret"
	secured := func(spec string) *Result {
		return convertIngress(t, Options{}, webAndAPIWorkloads(),
			ingressDoc("open", "", "tls: [{hosts: [a.test, b.test, c.w.test]}]\ndefaultBackend: {service: {name: web, port: {number: 80}}}\n"+ingressRules(
				ingressRule("a.test", ingressPath("/", "Prefix", "web")),
				ingressRule("b.test", ingressPath("/", "Prefix", "web")),
				ingressRule("own.w.test", ingressPath("/", "Prefix", "web")),
				ingressRule("", ingressPath("/any", "Prefix", "web")))),
			ingressDoc("secured", annotation+": default/ca", spec))
	}
	message := func(places string) []string {
		return []string{"Ingress secured: all requests to " + places + " will return 503, including paths of other Ingresses, because the proxy cannot apply annotation " + annotation + ", which protects whole hosts"}
	}

	r := secured(ingressRules(ingressRule("a.test", ingressPath("/private", "Prefix", "api")), ingressRule("*.w.test", ingressPath("/", "Prefix", "api"))))
	for _, server := range []string{"http", "https"} {
		assertAnswers(t, r, server, map[string]string{"a.test/private": "503", "a.test/": "503", "a.test/x": "503", "c.w.test/": "503"})
	}
	assertAnswers(t, r, "http", map[string]string{"one.w.test/x": "503", "own.w.test/": "web:8080", "b.test/": "308", "other.test/": "web:8080", "other.test/any": "web:8080"})
	assert.Equal(t, message("a.test, *.w.test"), messagesOf(r, WarningSkip))
	assert.NotContains(t, fmt.Sprint(messagesOf(r, WarningNotice)), "https://a.test")

	for _, spec := range []string{
		ingressRules(ingressRule("", ingressPath("/private", "Prefix", "api"))),
		"defaultBackend: {service: {name: api, port: {number: 80}}}",
	} {
		r = secured(spec)
		assertAnswers(t, r, "http", map[string]string{"other.test/any": "503", "other.test/": "503", "own.w.test/": "web:8080"})
		assertAnswers(t, r, "https", map[string]string{"b.test/": "web:8080", "c.w.test/": "503"})
		assert.Equal(t, message("every host without its own rules"), messagesOf(r, WarningSkip))
	}

	r = secured("rules: [{host: a.test}]")
	assertAnswers(t, r, "https", map[string]string{"a.test/": "503"})
}

func TestIngressAnnotations(t *testing.T) {
	const nginx = "nginx.ingress.kubernetes.io/"
	one := func(annotations, spec string, docs ...string) *Result {
		return convertIngress(t, Options{IngressHTTPSPort: 8443}, append([]string{webAndAPIWorkloads(), ingressDoc("demo", annotations, spec)}, docs...)...)
	}
	root := ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web")))
	secured := "tls: [{hosts: [a.test]}]\n" + root

	t.Run("redirect", func(t *testing.T) {
		handler := serve(t, proxyConfig(t, one("", secured)).Apps.HTTP.Servers["http"].Routes, "a.test", "/")[0]
		assert.Equal(t, 308, handler.StatusCode)
		assert.JSONEq(t, `{"Location": ["https://{http.request.host}:8443{http.request.uri}"]}`, string(handler.Headers))
		assertAnswers(t, one(nginx+`ssl-redirect: "false"`, secured), "http", map[string]string{"a.test/": "web:8080"})
		hostless := serve(t, proxyConfig(t, one("", "tls: [{}]\n"+ingressRules(ingressRule("", ingressPath("/", "Prefix", "web"))))).Apps.HTTP.Servers["http"].Routes, "[::1]", "/")
		assert.JSONEq(t, `{"Location": ["https://{http.regexp.ipv6.0}:8443{http.request.uri}"]}`, string(hostless[0].Headers))
		assertAnswers(t, one(nginx+`ssl-redirect: "false", `+nginx+`force-ssl-redirect: "true"`, secured), "http", map[string]string{"a.test/": "308"})
		plain := one(nginx+`force-ssl-redirect: "true"`, root)
		assertAnswers(t, plain, "http", map[string]string{"a.test/": "web:8080"})
		assert.Equal(t, []string{"skipped annotation " + nginx + "force-ssl-redirect of Ingress demo: a.test has no TLS"}, messagesOf(plain, WarningSkip))
	})

	t.Run("backend protocol", func(t *testing.T) {
		insecure := map[string]any{"insecure_skip_verify": true}
		for protocol, want := range map[string]map[string]any{
			"HTTP":  {"protocol": "http"},
			"HTTPS": {"protocol": "http", "tls": insecure},
			"GRPC":  {"protocol": "http", "versions": []any{"h2c", "2"}},
			"GRPCS": {"protocol": "http", "tls": insecure, "versions": []any{"2"}},
		} {
			r := one(nginx+"backend-protocol: "+protocol, root)
			assert.Empty(t, r.Skipped())
			assert.Equal(t, want, serve(t, proxyConfig(t, r).Apps.HTTP.Servers["http"].Routes, "a.test", "/")[0].Transport, protocol)
		}
		assert.Equal(t, []string{"skipped annotation " + nginx + "backend-protocol of Ingress demo: its value is not supported"}, messagesOf(one(nginx+"backend-protocol: FCGI", root), WarningSkip))
	})

	t.Run("regular expressions", func(t *testing.T) {
		r := one(nginx+"rewrite-target: /new/$2x", ingressRules(ingressRule("a.test", ingressPath("/old(/|$)(.*)", "ImplementationSpecific", "api"))),
			ingressDoc("plain", "", ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web"), ingressPath("/docs", "Exact", "api")))))
		assertAnswers(t, r, "http", map[string]string{"a.test/OLD/x": "api:9090", "a.test/older": "web:8080", "a.test/Docs/x": "api:9090", "a.test/x/old/": "web:8080"})
		assert.Equal(t, "/new/a/b/cx", rewritten(t, r, "a.test", "/old/a%2Fb/c"))
		assert.Equal(t, "/new/%C3%A9%3F%25%23%2520x", rewritten(t, r, "a.test", "/%6Fld/%C3%A9%3f%25%23%2520"))
		assert.Equal(t, "/new/x", rewritten(t, r, "a.test", "/old"))
		assert.Empty(t, r.Skipped())
		plain := serve(t, proxyConfig(t, r).Apps.HTTP.Servers["http"].Routes, "a.test", "/docs")
		assert.Equal(t, "reverse_proxy", plain[0].Handler)

		literal := one(nginx+"rewrite-target: '/{env.HOME}$1'", ingressRules(ingressRule("a.test", ingressPath("/(.*)", "ImplementationSpecific", "api"))))
		assert.Equal(t, "/%7Benv.HOME%7Dx", rewritten(t, literal, "a.test", "/x"))
		accents := one(nginx+"rewrite-target: $2", ingressRules(ingressRule("a.test", ingressPath("/café(/|$)(.*)", "ImplementationSpecific", "api"), ingressPath("/100%(/|$)", "ImplementationSpecific", "api"))))
		assert.Equal(t, "/x", rewritten(t, accents, "a.test", "/caf%C3%A9/x"))
		assert.Equal(t, "503", rewritten(t, accents, "a.test", "/100%25"))
		dots := one(nginx+"rewrite-target: /app/$1", ingressRules(ingressRule("a.test", ingressPath("/x(.*)", "ImplementationSpecific", "api"))))
		assert.Equal(t, "/app/.y", rewritten(t, dots, "a.test", "/x.y"))
		assert.Equal(t, "400", rewritten(t, dots, "a.test", "/x../y"))
		assert.Equal(t, "400", rewritten(t, dots, "a.test", "/x%2e"))
		assert.Equal(t, []string{"path /100%(/|$) of host a.test in Ingress demo: the proxy cannot match %, # and ? when it applies rewrite-target; such requests may return 503"}, messagesOf(accents, WarningSkip))
		query := one(nginx+"rewrite-target: '/find?q=$1'", ingressRules(ingressRule("a.test", ingressPath("/(.*)", "ImplementationSpecific", "api"))))
		assert.Equal(t, "/find?q={http.regexp.path.1}&{http.request.uri.query}", serve(t, proxyConfig(t, query).Apps.HTTP.Servers["http"].Routes, "a.test", "/x")[1].Routes[0].Handle[0].URI)
		for _, target := range []string{"$scheme://b.test/", "/$host"} {
			assert.Equal(t, []string{"skipped annotation " + nginx + "rewrite-target of Ingress demo: its value is not supported"},
				messagesOf(one(nginx+"rewrite-target: '"+target+"'", root), WarningSkip))
		}

		lookahead := ingressRules(ingressRule("a.test", ingressPath("/admin(?!/public)", "ImplementationSpecific", "api"), ingressPath("/", "Prefix", "web")))
		invalid := one(nginx+`use-regex: "true"`, lookahead)
		assertAnswers(t, invalid, "http", map[string]string{"a.test/admin": "web:8080"})
		assert.Equal(t, []string{"skipped path /admin(?!/public) of host a.test in Ingress demo: Go cannot parse this regular expression; other paths of this host may receive its requests"}, messagesOf(invalid, WarningSkip))
		restricted := one(nginx+`use-regex: "true", `+nginx+"auth-type: basic", lookahead, ingressDoc("open", "", ingressRules(ingressRule("a.test", ingressPath("/x", "Prefix", "web")))))
		assertAnswers(t, restricted, "http", map[string]string{"a.test/admin": "503", "a.test/Admin/x": "503", "a.test/x": "web:8080"})
	})

	t.Run("access restrictions", func(t *testing.T) {
		for _, annotation := range []string{
			nginx + "auth-url", nginx + "auth-type", nginx + "whitelist-source-range",
			nginx + "allowlist-source-range", nginx + "denylist-source-range", "traefik.ingress.kubernetes.io/router.middlewares",
		} {
			r := one(annotation+": value", "tls: [{hosts: [a.test]}]\n"+ingressRules(ingressRule("a.test", ingressPath("/private", "Prefix", "api"))),
				ingressDoc("open", "", ingressRules(ingressRule("a.test", ingressPath("/", "Prefix", "web")))))
			assertAnswers(t, r, "http", map[string]string{"a.test/private/x": "503", "a.test/": "308"})
			assertAnswers(t, r, "https", map[string]string{"a.test/private": "503", "a.test/": "web:8080"})
			assert.Equal(t, []string{"Ingress demo: all its paths will return 503, because the proxy cannot apply the access restrictions of annotation " + annotation}, messagesOf(r, WarningSkip))
		}
	})

	t.Run("others", func(t *testing.T) {
		base := one("", root)
		silent := one(`helm.sh/resource-policy: keep, meta.helm.sh/release-name: x, kubernetes.io/ingress.class: nginx, cert-manager.io/cluster-issuer: x`, root)
		assert.Equal(t, base.Warnings, silent.Warnings)
		tuned := one(nginx+"proxy-body-size: 1m, "+nginx+`proxy-read-timeout: "60", external-dns.alpha.kubernetes.io/hostname: a.test`, root)
		assert.Empty(t, tuned.Skipped())
		assert.Subset(t, messagesOf(tuned, WarningNotice), []string{
			"Ingress demo: annotation " + nginx + "proxy-body-size, " + nginx + "proxy-read-timeout has no effect, the proxy uses the defaults of Caddy",
			"Ingress demo: external-dns annotations have no effect, no DNS records are created",
		})
		unknown := one(nginx+"enable-cors: x", root, ingressDoc("demo2", nginx+"enable-cors: x, example.org/a: b", ingressRules(ingressRule("b.test", ingressPath("/", "Prefix", "web")))))
		assertAnswers(t, unknown, "http", map[string]string{"a.test/": "web:8080", "b.test/": "web:8080"})
		assert.Equal(t, []string{
			"skipped annotation example.org/a of Ingress demo2: the proxy does not support it",
			"skipped annotation " + nginx + "enable-cors of Ingress demo, demo2: the proxy does not support it",
		}, messagesOf(unknown, WarningSkip))
		assert.ElementsMatch(t, slices.Collect(maps.Keys(proxyFiles(base))), []string{"caddy.json"})
	})
}
