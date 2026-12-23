// Copyright © 2026 TeaChart Authors

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/release"
)

const ingressProxy = "teachart-ingress"

func ingressTestChart(t *testing.T) string {
	t.Helper()
	return writePackageChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml": "ingress: true\ntls: false\npath: /\nserviceType: ClusterIP\nextra: \"\"\n",
		"templates/all.yaml": `{{- range compact (list "web" "api" .Values.extra) }}
apiVersion: v1
kind: Pod
metadata: {name: {{ . }}, labels: {app: {{ . }}}}
spec:
  containers: [{name: main, image: nginx, ports: [{containerPort: 80}]}]
---
{{- end }}
apiVersion: v1
kind: Service
metadata: {name: web}
spec:
  type: {{ .Values.serviceType }}
  selector: {app: web}
  ports: [{port: 8080, targetPort: 80}]
{{- if .Values.ingress }}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: web}
spec:
  {{- if .Values.tls }}
  tls: [{hosts: [web.example.com]}]
  {{- end }}
  rules:
    - host: web.example.com
      http: {paths: [{path: {{ .Values.path }}, pathType: Prefix, backend: {service: {name: web, port: {number: 8080}}}}]}
{{- end }}
`,
	})
}

// requireProxy checks the host port of the deployed proxy, or that there is none if httpPort is empty.
func (p *testProject) requireProxy(httpPort string) {
	p.t.Helper()
	if httpPort == "" {
		require.NotContains(p.t, p.client.project.AllServices(), ingressProxy)
		return
	}
	require.Contains(p.t, p.client.project.Services, ingressProxy)
	ports := p.client.project.Services[ingressProxy].Ports
	require.Len(p.t, ports, 1)
	require.Equal(p.t, httpPort, ports[0].Published)
}

func TestIngressFlags(t *testing.T) {
	chart := ingressTestChart(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"HTTP port without ingress", []string{"--ingress-http-port", "8080"}, "--ingress-http-port requires --ingress"},
		{"HTTPS port without ingress", []string{"--ingress-https-port", "443"}, "--ingress-https-port requires --ingress"},
		{"ingress turned off", []string{"--ingress=false", "--ingress-http-port", "8080"}, "--ingress-http-port requires --ingress"},
		{"zero", []string{"--ingress", "--ingress-http-port", "0"}, "invalid --ingress-http-port 0"},
		{"negative", []string{"--ingress", "--ingress-https-port", "-1"}, "invalid --ingress-https-port -1"},
		{"too large", []string{"--ingress", "--ingress-https-port", "65536"}, "invalid --ingress-https-port 65536"},
		{"equal ports", []string{"--ingress", "--set", "tls=true", "--ingress-http-port", "8443", "--ingress-https-port", "8443"}, "8443"},
		{"HTTP on the default HTTPS port", []string{"--ingress", "--set", "tls=true", "--ingress-http-port", "443"}, "443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh := newTestProject(t)
			assert.ErrorContains(t, fresh.requireUnchanged(newInstallCmd, append([]string{"--dir", chart}, tc.args...)...), tc.want)
			assert.NoDirExists(t, fresh.path())

			installed := newTestProject(t)
			installed.mustRun(newInstallCmd, "--dir", chart)
			assert.ErrorContains(t, installed.requireUnchanged(newUpgradeCmd, tc.args...), tc.want)
			assert.ErrorContains(t, installed.previewError(tc.args...), tc.want)

			output := filepath.Join(t.TempDir(), "out")
			_, _, err := runTeachart(t, append([]string{"convert", chart, "-o", output}, tc.args...)...)
			assert.ErrorContains(t, err, tc.want)
			assert.NoDirExists(t, output)
			_, _, err = runTeachart(t, append([]string{"template", chart}, tc.args...)...)
			assert.ErrorContains(t, err, tc.want)
			_, _, err = runTeachart(t, append([]string{"lint", chart}, tc.args...)...)
			assert.Error(t, err)
		})
	}

	t.Run("equal ports without TLS", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, "--ingress", "--ingress-http-port", "8443", "--ingress-https-port", "8443")
		p.requireProxy("8443")
	})

	t.Run("supported by every command", func(t *testing.T) {
		args := []string{"--ingress", "--ingress-http-port", "18080", "--ingress-https-port", "18443", "--set", "tls=true"}
		output := filepath.Join(t.TempDir(), "out")
		_, _, err := runTeachart(t, append([]string{"convert", chart, "-o", output}, args...)...)
		require.NoError(t, err)
		converted, err := os.ReadFile(filepath.Join(output, "compose.yaml"))
		require.NoError(t, err)
		template, _, err := runTeachart(t, append([]string{"template", chart}, args...)...)
		require.NoError(t, err)
		lint, _, err := runTeachart(t, append([]string{"lint", chart}, args...)...)
		require.NoError(t, err)
		for _, out := range []string{string(converted), template, lint} {
			assert.Contains(t, out, ingressProxy)
			assert.Contains(t, out, "18080")
			assert.Contains(t, out, "18443")
		}
	})

	t.Run("chart without Ingress", func(t *testing.T) {
		p := newTestProject(t)
		_, stderr := p.mustRun(newInstallCmd, "--dir", chart, "--ingress", "--strict", "--set", "ingress=false")
		assert.Contains(t, stderr, "Ingress")
		p.requireProxy("")
		assert.True(t, p.record().Helm.Ingress)
		assert.Empty(t, p.entry(1).IngressService)
	})

	t.Run("port conflict", func(t *testing.T) {
		p := newTestProject(t)
		_, stderr := p.mustRun(newInstallCmd, "--dir", chart, "--ingress", "--ingress-http-port", "8080", "--set", "serviceType=LoadBalancer")
		assert.Contains(t, stderr, "host port 8080/tcp is published by several services: "+ingressProxy+", web")
	})

	t.Run("Compose to Helm", func(t *testing.T) {
		dir := t.TempDir()
		input := filepath.Join(dir, "compose.yaml")
		require.NoError(t, os.WriteFile(input, []byte("name: demo\nservices: {web: {image: nginx}}\n"), 0o600))
		_, stderr, err := runTeachart(t, "convert", input, "-o", filepath.Join(dir, "out"), "--strict",
			"--ingress", "--ingress-http-port", "0", "--ingress-https-port", "8443")
		require.NoError(t, err)
		for _, flag := range []string{"--ingress", "--ingress-http-port", "--ingress-https-port"} {
			assert.Contains(t, stderr, "WARNING: "+flag+" has no effect for Compose to Helm conversion\n")
		}
	})

	t.Run("TeaChart chart", func(t *testing.T) {
		tea := teaTestChart(t)
		plain, p := newTestProject(t), newTestProject(t)
		plain.mustRun(newInstallCmd, "--dir", tea)
		_, stderr := p.mustRun(newInstallCmd, "--dir", tea, "--ingress")
		assert.Empty(t, stderr)
		assert.Equal(t, plain.client.project.ServiceNames(), p.client.project.ServiceNames())
		assert.Empty(t, p.entry(1).IngressService)
	})
}

func TestIngressReleaseSettings(t *testing.T) {
	chart := ingressTestChart(t)

	t.Run("reuse, turn off and roll back", func(t *testing.T) {
		p := newTestProject(t)
		requirePorts := func(enabled bool, http, https int) {
			t.Helper()
			require.Equal(t, release.Helm{Namespace: "default", Ingress: enabled, IngressHTTPPort: http, IngressHTTPSPort: https}, p.record().Helm)
			require.Equal(t, 1, p.record().SchemaVersion)
		}
		p.mustRun(newInstallCmd, "--dir", chart, "--ingress")
		p.requireProxy("80")
		requirePorts(true, 80, 443)

		p.mustRun(newUpgradeCmd, "--ingress-http-port", "18080", "--ingress-https-port", "18443")
		p.requireProxy("18080")
		requirePorts(true, 18080, 18443)
		stdout, _ := p.preview()
		assert.Contains(t, stdout, noChanges)
		stdout, _ = p.preview("--ingress-http-port", "18081")
		assert.Contains(t, stdout, "18081")
		stdout, _ = p.preview("--ingress=false")
		assert.Contains(t, stdout, "-  "+ingressProxy)

		p.mustRun(newUpgradeCmd, "--set", "path=/new")
		p.requireProxy("18080")
		requirePorts(true, 18080, 18443)
		require.ErrorContains(t, p.requireUnchanged(newUpgradeCmd, "--ingress=false", "--ingress-http-port", "18080"), "requires --ingress")

		p.mustRun(newUpgradeCmd, "--ingress=false")
		p.requireProxy("")
		requirePorts(false, 18080, 18443)
		p.mustRun(newUpgradeCmd)
		p.requireProxy("")
		requirePorts(false, 18080, 18443)

		p.mustRun(newRollbackCmd, "3")
		p.requireProxy("18080")
		requirePorts(true, 18080, 18443)
		p.mustRun(newUpgradeCmd)
		p.requireProxy("18080")

		p.mustRun(newUpgradeCmd, "--ingress=false")
		p.mustRun(newUpgradeCmd, "--ingress")
		p.requireProxy("18080")
		requirePorts(true, 18080, 18443)
	})

	t.Run("record without the fields", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart)
		for _, path := range []string{release.Path(p.path()), p.entryPath(1)} {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NotContains(t, string(raw), `"ingress`)
		}
		p.mustRun(newUpgradeCmd)
		p.requireProxy("")
		require.Equal(t, release.Helm{Namespace: "default"}, p.record().Helm)
		require.ErrorContains(t, p.requireUnchanged(newUpgradeCmd, "--ingress-http-port", "18080"), "requires --ingress")
		p.mustRun(newUpgradeCmd, "--ingress")
		p.requireProxy("80")
		p.mustRun(newRollbackCmd, "1")
		p.requireProxy("")
		require.Equal(t, release.Helm{Namespace: "default"}, p.record().Helm)
	})

	requireSelection := func(t *testing.T, p *testProject, deployed ...string) {
		t.Helper()
		require.Equal(t, deployed, p.client.selected)
		require.ElementsMatch(t, deployed, p.client.project.ServiceNames())
		require.Equal(t, []string{"web"}, p.record().Services)
		require.Len(t, p.record().ServiceIdentities, 1)
		require.Contains(t, p.record().ServiceIdentities, "web")
	}

	t.Run("selected services", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, "web", "--ingress", "--ingress-http-port", "18080")
		requireSelection(t, p, "web", ingressProxy)
		require.Equal(t, ingressProxy, p.entry(1).IngressService)
		p.client.services = []string{"web", ingressProxy}
		p.mustRun(newUpgradeCmd)
		requireSelection(t, p, "web", ingressProxy)
		p.withoutEffects(func() {
			_, stderr := p.mustRun(newDiffCmd)
			assert.Contains(t, stderr, "only these services and their dependencies: web, "+ingressProxy+"\n")
		})

		p.mustRun(newUpgradeCmd, "--ingress=false")
		requireSelection(t, p, "web")
		p.requireProxy("")
		p.mustRun(newUpgradeCmd)
		requireSelection(t, p, "web")

		_, stderr := p.mustRun(newRollbackCmd, "2")
		requireSelection(t, p, "web", ingressProxy)
		p.requireProxy("18080")
		assert.NotContains(t, stderr, "not in the service selection")
		p.mustRun(newRollbackCmd, "3")
		requireSelection(t, p, "web")
		p.requireProxy("")

		require.ErrorContains(t, p.failUp(newUpgradeCmd, "--ingress"), "run `teachart rollback` to return to revision 6")
		p.mustRun(newRollbackCmd)
		requireSelection(t, p, "web")
	})

	t.Run("proxy appears for a recorded selection", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, "web")
		requireSelection(t, p, "web")
		p.mustRun(newUpgradeCmd, "--ingress")
		requireSelection(t, p, "web", ingressProxy)
		p.mustRun(newUpgradeCmd, "api")
		require.Equal(t, []string{"api", ingressProxy}, p.client.selected)
		require.Equal(t, []string{"web"}, p.record().Services)
		p.mustRun(newUpgradeCmd, ingressProxy)
		require.Equal(t, []string{ingressProxy}, p.client.selected)
		require.Equal(t, []string{"web"}, p.record().Services)
		p.mustRun(newRollbackCmd, "1")
		requireSelection(t, p, "web")
		p.requireProxy("")
	})

	t.Run("services named for a full release", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, "--ingress")
		require.Empty(t, p.client.selected)
		require.Empty(t, p.record().Services)
		p.mustRun(newUpgradeCmd, "web")
		require.Equal(t, []string{"web", ingressProxy}, p.client.selected)
		require.Empty(t, p.record().Services)
	})

	t.Run("proxy named explicitly", func(t *testing.T) {
		p := newTestProject(t)
		err := p.requireUnchanged(newInstallCmd, "--dir", chart, ingressProxy, "--ingress")
		require.ErrorContains(t, err, "cannot install only "+ingressProxy)
		p.mustRun(newInstallCmd, "--dir", chart, ingressProxy, "web", "--ingress")
		requireSelection(t, p, "web", ingressProxy)
		p.mustRun(newUpgradeCmd, "--ingress=false")
		requireSelection(t, p, "web")
	})

	t.Run("chart service with the name of the proxy", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, ingressProxy, "--set", "extra="+ingressProxy, "--ingress")
		proxy := p.entry(1).IngressService
		require.NotEmpty(t, proxy)
		require.NotEqual(t, ingressProxy, proxy)
		for _, args := range [][]string{nil, {"--ingress=false"}, {"--ingress"}} {
			p.mustRun(newUpgradeCmd, args...)
			require.Equal(t, []string{ingressProxy}, p.record().Services)
			require.Contains(t, p.client.selected, ingressProxy)
		}
		require.Equal(t, []string{ingressProxy, proxy}, p.client.selected)
	})
}
