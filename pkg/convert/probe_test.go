package convert

import (
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func probedDeployment(container string) string {
	return deployment("web", "containers:\n- name: web\n  image: nginx\n"+indent(container, 2))
}

func probeScript(t *testing.T, svc types.ServiceConfig) string {
	t.Helper()
	require.NotNil(t, svc.HealthCheck)
	test := svc.HealthCheck.Test
	script, ok := strings.CutPrefix(test[len(test)-1], `run() { /.teachart-probe/ld.so --library-path /.teachart-probe/lib "/.teachart-probe/$@"; }`+"\n")
	require.True(t, ok)
	return script
}

func TestConvertNetworkProbes(t *testing.T) {
	r := convertManifest(t, deployment("web", `containers:
- {name: http, image: nginx, livenessProbe: {httpGet: {path: /healthz, port: 8080}}}
- {name: tcp, image: redis, livenessProbe: {tcpSocket: {port: 6379}}}
- {name: plain, image: busybox}`))
	assert.Empty(t, r.Warnings)
	p := reloadCompose(t, r)
	assert.ElementsMatch(t, []string{"web-http", "web-tcp", "web-plain", "teachart-probe"}, p.ServiceNames())
	assert.NotContains(t, r.ServiceIdentities, "teachart-probe")
	assert.Equal(t, map[string]string{"teachart-probe": "teachart-probe"}, r.VolumeOwners)

	helper := p.Services["teachart-probe"]
	assert.Equal(t, probeToolsImage, helper.Image)
	assert.Equal(t, "root", helper.User)
	assert.Equal(t, "no", helper.Restart)
	assert.Empty(t, helper.DependsOn)
	assert.Equal(t, map[string]any{"composeOnly": true}, helper.Extensions[kubeKey])
	assert.Equal(t, types.ShellCommand{probeToolsScript}, helper.Command)
	require.Len(t, helper.Volumes, 1)
	assert.False(t, helper.Volumes[0].ReadOnly)

	for _, name := range []string{"web-http", "web-tcp"} {
		svc := p.Services[name]
		require.Len(t, svc.Volumes, 1)
		assert.Equal(t, types.ServiceVolumeConfig{
			Type: "volume", Source: "teachart-probe", Target: "/.teachart-probe", ReadOnly: true, Volume: &types.ServiceVolumeVolume{NoCopy: true},
		}, svc.Volumes[0])
		assert.Equal(t, types.DependsOnConfig{"teachart-probe": {Condition: conditionCompleted, Required: true}}, svc.DependsOn)
		ext := svc.Extensions[kubeKey].(map[string]any)
		assert.Equal(t, true, ext["composeOnlyHealthcheck"])
		assert.Equal(t, []any{"/.teachart-probe"}, ext["excludeVolumes"])
		assert.Contains(t, ext, "livenessProbe")
		assert.Equal(t, types.HealthCheckTest{
			"CMD", "/.teachart-probe/ld.so", "--preload", "", "--library-path", "/.teachart-probe/lib", "/.teachart-probe/busybox", "env", "-i", "OPENSSL_CONF=/dev/null",
			"/.teachart-probe/ld.so", "--library-path", "/.teachart-probe/lib", "/.teachart-probe/busybox", "sh", "-c",
		}, svc.HealthCheck.Test[:16])
	}
	assert.Empty(t, p.Services["web-plain"].Volumes)
	assert.Equal(t, `set -- $(run busybox hostname -i)
out=$(run curl -q -gsk --http1.1 --path-as-is --max-filesize 10240 -m 1 -o /dev/null -w '%{http_code} %{errormsg}' -H 'User-Agent: kube-probe/1.37' -H 'Accept: */*' http://"${1:?no IP address}":8080'/healthz')
case $out in [23]??\ *) exit 0 ;; esac
echo "HTTP status $out"
exit 1`, probeScript(t, p.Services["web-http"]))
	assert.Equal(t, `set -- $(run busybox hostname -i)
run busybox nc -z -w 1 -- "${1:?no IP address}" 6379 && exit 0
echo "Cannot connect to $1 port 6379"
exit 1`, probeScript(t, p.Services["web-tcp"]))
}

func TestConvertNetworkProbeTargets(t *testing.T) {
	const ports = "ports: [{name: admin, containerPort: 9090}, {name: http, containerPort: 8080}]\n"
	for name, tc := range map[string]struct{ probe, want string }{
		"named port":       {"httpGet: {path: /, port: http}", `:8080'/')`},
		"numeric string":   {"httpGet: {path: /, port: '81'}", `:81'/')`},
		"empty path":       {"httpGet: {port: 80}", `:80'/')`},
		"no leading slash": {"httpGet: {path: healthz, port: 80}", `:80'/healthz')`},
		"query":            {"httpGet: {path: '/x?a=1&b=2', port: 80}", `'/x?a=1&b=2')`},
		"special":          {`httpGet: {path: "/[a]{b}/../$HOME/$(id)/it's", port: 80}`, `'/[a]{b}/../$HOME/$(id)/it'\''s')`},
		"unsendable":       {`httpGet: {path: "/a b\té", port: 80}`, `'/a%20b%09%C3%A9')`},
		"host":             {"httpGet: {path: /, port: 80, host: example.test}", ` http://'example.test:80''/')`},
		"IPv6 host":        {"httpGet: {path: /, port: 80, host: '::1'}", ` http://'[::1]:80''/')`},
		"HTTPS":            {"httpGet: {path: /, port: 443, scheme: HTTPS}", `-gsk --http1.1 `},
		"HTTPS URL":        {"httpGet: {path: /, port: 443, scheme: HTTPS}", ` https://"${1:?no IP address}":443'/')`},
		"h2c":              {"httpGet: {path: /, port: 80, protocol: HTTP2}", ` --http2-prior-knowledge `},
		"HTTP1":            {"httpGet: {path: /, port: 80, protocol: HTTP1}", ` --http1.1 `},
		"headers":          {`httpGet: {port: 80, httpHeaders: [{name: x-a, value: "it's $HOME"}, {name: X-A, value: "2"}, {name: X-Empty, value: ""}]}`, ` -H 'X-A: it'\''s $HOME' -H 'X-A: 2' -H 'X-Empty;' `},
		"Host header":      {"httpGet: {port: 80, httpHeaders: [{name: host, value: a.test}, {name: Host, value: b.test}]}", ` -H 'Accept: */*' -H 'Host: a.test' http`},
		"overridden":       {"httpGet: {port: 80, httpHeaders: [{name: user-agent, value: me}, {name: Accept, value: text/plain}]}", `errormsg}' -H 'User-Agent: me' -H 'Accept: text/plain' http`},
		"removed defaults": {"httpGet: {port: 80, httpHeaders: [{name: User-Agent, value: ''}, {name: Accept, value: ''}]}", ` -H 'User-Agent:' -H 'Accept:' http`},
		"TCP named port":   {"tcpSocket: {port: admin}", `"${1:?no IP address}" 9090 `},
		"TCP host":         {"tcpSocket: {port: 80, host: '::1'}", "set -- '::1'\n"},
		"TCP quoted host":  {"tcpSocket: {port: 80, host: \"a'; reboot\"}", `set -- 'a'\''; reboot'` + "\n"},
		"quoted host":      {"httpGet: {port: 80, host: \"a'; reboot\"}", ` http://'a'\''; reboot:80''/')`},
		"timeout":          {"{httpGet: {port: 80}, timeoutSeconds: 7}", ` -m 7 `},
		"TCP timeout":      {"{tcpSocket: {port: 80}, timeoutSeconds: 7}", ` -w 7 `},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.HasPrefix(tc.probe, "{") {
				tc.probe = "{" + tc.probe + "}"
			}
			r := convertManifest(t, probedDeployment(ports+"livenessProbe: "+tc.probe))
			assert.Empty(t, r.Warnings)
			assert.Contains(t, probeScript(t, reloadCompose(t, r).Services["web"]), tc.want)
		})
	}

	for probe, reason := range map[string]string{
		"httpGet: {port: metrics}":   `skipped httpGet livenessProbe of service web: the container has no port named "metrics"`,
		"tcpSocket: {port: metrics}": `skipped tcpSocket livenessProbe of service web: the container has no port named "metrics"`,
		"tcpSocket: {port: 0}":       "skipped tcpSocket livenessProbe of service web: invalid port 0",
		`httpGet: {port: 80, httpHeaders: [{name: X, value: "a\r\nb: c"}]}`: `skipped httpGet livenessProbe of service web: invalid HTTP header "X"`,
	} {
		r := convertManifest(t, probedDeployment(ports+"livenessProbe: {"+probe+"}"))
		assert.Equal(t, []Warning{{WarningSkip, reason}}, r.Warnings)
		require.Len(t, r.Project.Services, 1, probe)
		web := r.Project.Services["web"]
		assert.Nil(t, web.HealthCheck)
		assert.NotContains(t, web.Extensions[kubeKey], "composeOnlyHealthcheck")
	}

	const sibling = "port 9000 belongs to container side of the same pod, which has a different IP address in Compose"
	for name, tc := range map[string]struct{ ports, probe, side, reason string }{
		"sibling port":         {"", "httpGet: {port: 9000}", "", sibling},
		"sibling TCP port":     {"", "tcpSocket: {port: 9000}", "", sibling},
		"sibling string port":  {"", "httpGet: {port: '9000'}", "", sibling},
		"restartable init":     {"", "httpGet: {port: 9000}", "restartPolicy: Always, ", sibling},
		"sibling named port":   {"", "httpGet: {port: side}", "", `the container has no port named "side"`},
		"own UDP port":         {"{containerPort: 9000, protocol: UDP}", "httpGet: {port: 9000}", "", sibling},
		"own port":             {"{containerPort: 9000}", "httpGet: {port: 9000}", "", ""},
		"host":                 {"", "httpGet: {port: 9000, host: example.test}", "", ""},
		"TCP host":             {"", "tcpSocket: {port: 9000, host: example.test}", "", ""},
		"undeclared port":      {"", "httpGet: {port: 9001}", "", ""},
		"sibling UDP port":     {"", "httpGet: {port: 9002}", "", ""},
		"finished init's port": {"", "httpGet: {port: 9000}", "restartPolicy: null, ", ""},
	} {
		side := "{name: side, image: busybox, " + tc.side + "ports: [{name: side, containerPort: 9000}, {containerPort: 9002, protocol: UDP}]}"
		containers := "containers:\n- {name: main, image: nginx, ports: [" + tc.ports + "], livenessProbe: {" + tc.probe + "}}\n"
		if tc.side != "" {
			containers = "initContainers:\n- " + side + "\n" + containers
		} else {
			containers += "- " + side + "\n"
		}
		r := convertManifest(t, deployment("web", containers))
		service := "web"
		if tc.side == "" {
			service = "web-main"
		}
		kind, _, _ := strings.Cut(tc.probe, ":")
		var want []Warning
		if tc.reason != "" {
			want = []Warning{{WarningSkip, "skipped " + kind + " livenessProbe of service " + service + ": " + tc.reason}}
		}
		assert.Equal(t, want, r.Skipped(), name)
		assert.Equal(t, tc.reason == "", r.Project.Services[service].HealthCheck != nil, name)
	}
}

func TestConvertNetworkProbeTimings(t *testing.T) {
	for name, tc := range map[string]struct{ probes, want string }{
		"defaults": {"livenessProbe: {tcpSocket: {port: 80}}", "{interval: 10s, timeout: 6s, retries: 3}"},
		"custom": {
			"livenessProbe: {tcpSocket: {port: 80}, periodSeconds: 5, timeoutSeconds: 2, failureThreshold: 7, initialDelaySeconds: 30}",
			"{interval: 5s, timeout: 7s, retries: 7, start_period: 30s}",
		},
		"startup defaults": {
			"livenessProbe: {tcpSocket: {port: 80}}\nstartupProbe: {exec: {command: [check]}}",
			"{interval: 10s, timeout: 6s, retries: 3, start_period: 30s}",
		},
		"startup": {
			"livenessProbe: {httpGet: {port: 80}, initialDelaySeconds: 4}\nstartupProbe: {httpGet: {port: 80}, initialDelaySeconds: 1, periodSeconds: 2, failureThreshold: 10}",
			"{interval: 10s, timeout: 6s, retries: 3, start_period: 25s}",
		},
		"exec ignores startup": {
			"livenessProbe: {exec: {command: [check]}, initialDelaySeconds: 4}\nstartupProbe: {httpGet: {port: 80}}",
			"{interval: 10s, timeout: 1s, retries: 3, start_period: 4s}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			content, err := convertManifest(t, probedDeployment(tc.probes)).MarshalYAML()
			require.NoError(t, err)
			web := parseYAML(t, string(content))["services"].(map[string]any)["web"].(map[string]any)
			check := web["healthcheck"].(map[string]any)
			delete(check, "test")
			assert.Equal(t, parseYAML(t, tc.want), check)
		})
	}
}

func TestNetworkProbeDependencies(t *testing.T) {
	const probed = "containers:\n- {name: main, image: busybox, livenessProbe: {httpGet: {port: 80}}}\n"
	const init = "initContainers:\n- {name: first, image: busybox}\n"
	r := convertManifest(t, joinDocs(
		workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 2\nserviceName: db\nvolumeClaimTemplates: [{metadata: {name: data}}]",
			"containers:\n- {name: main, image: busybox, livenessProbe: {tcpSocket: {port: 80}}, volumeMounts: [{name: data, mountPath: /data, subPath: pg}]}"),
		deployment("app", init+probed),
		deployment("teachart-probe", "containers: [{name: main, image: nginx}]"),
		withAnnotation(workloadManifest("batch/v1", "Job", "migrate", "", "restartPolicy: Never\n"+init+probed), hookAnnotation, hookPreInstall),
	))
	assert.Empty(t, r.Warnings)
	p := reloadCompose(t, r)
	assertNoDependencyCycle(t, p)
	const helper = "teachart-probe-1"
	assert.Equal(t, "nginx", p.Services["teachart-probe"].Image)
	assert.Equal(t, probeToolsImage, p.Services[helper].Image)
	assert.Empty(t, p.Services[helper].DependsOn)
	for name, svc := range p.Services {
		_, waits := svc.DependsOn[helper]
		assert.Equal(t, svc.HealthCheck != nil, waits, name)
	}
	assert.Equal(t, conditionCompleted, p.Services["app"].DependsOn["migrate"].Condition)
	assert.Equal(t, types.ServiceConditionHealthy, p.Services["db-1"].DependsOn["db-0"].Condition)
	selected, err := p.WithSelectedServices([]string{"db-0"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"db-0", "db-0-volume-permissions", helper, "migrate", "migrate-init-first"}, selected.ServiceNames())
}

func TestNetworkProbeKeepsPodIPMetadata(t *testing.T) {
	p := reloadCompose(t, convertManifest(t, probedDeployment("env: [{name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}]\nlivenessProbe: {tcpSocket: {port: 80}}")))
	assert.Equal(t, true, p.Services["web"].Extensions[kubeKey].(map[string]any)["composeOnlyHealthcheck"])
}

func TestConvertOtherProbes(t *testing.T) {
	r := convertManifest(t, probedDeployment("livenessProbe: {grpc: {port: 9090}}\nreadinessProbe: {httpGet: {port: 80}}"))
	assert.Equal(t, []Warning{{WarningSkip, "skipped grpc livenessProbe of service web: only exec, httpGet and tcpSocket probes are converted"}}, r.Warnings)
	assert.Equal(t, []string{"web"}, r.Project.ServiceNames())
	assert.Empty(t, r.Project.Volumes)
	assert.Nil(t, r.Project.Services["web"].HealthCheck)
}
