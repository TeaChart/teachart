// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

const dockerHooksChart = `{{- define "pod" }}
      terminationGracePeriodSeconds: 1
      containers:
        - name: main
          image: busybox:1.37
          command: [sh, -c, {{ .run | quote }}]
          env:
            - {name: VERSION, value: {{ .root.Values.version | quote }}}
{{- end }}
{{- define "app" }}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: {{ .name }}}
spec:
  selector: {matchLabels: {app: {{ .name }}}}
  template:
    metadata: {labels: {app: {{ .name }}}}
    spec:
      {{- include "pod" (dict "root" .root "run" "trap 'exit 0' TERM; sleep 600 & wait") }}
            {{- if .root.Values.podIP }}
            - {name: POD_IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
            {{- end }}
{{- end }}
{{- define "job" }}
---
apiVersion: batch/v1
kind: Job
metadata:
  name: {{ .name }}
  annotations: {helm.sh/hook: "{{ .hook }}"}
spec:
  template:
    spec:
      restartPolicy: Never
      {{- if eq .name .root.Values.sidecarOf }}
      initContainers: [{name: proxy, image: busybox:1.37, restartPolicy: Always, command: [sh, -c, "trap '' TERM; sleep 600"]}]
      {{- end }}
      {{- include "pod" . }}
{{- end }}
{{- include "app" (dict "root" . "name" .Values.app) }}
{{- if .Values.extra }}
{{- include "app" (dict "root" . "name" "extra") }}
{{- end }}
{{- if .Values.cron }}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: tick}
spec:
  schedule: "* * * * *"
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          terminationGracePeriodSeconds: 1
          containers: [{name: tick, image: busybox:1.37, command: [sleep, "600"]}]
{{- end }}
{{- include "job" (dict "root" . "name" (print .Values.app "-seed") "hook" "pre-install" "run" "echo seed") }}
{{- include "job" (dict "root" . "name" .Values.job "hook" "pre-upgrade" "run" .Values.migrate) }}
{{- include "job" (dict "root" . "name" "report" "hook" "post-upgrade" "run" "echo report $VERSION") }}
`

func dockerOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	require.NoError(t, err, "docker %s: %s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

type dockerProject struct {
	*testProject
	chart string
}

func newDockerProject(t *testing.T, name string) *dockerProject {
	p := newTestProject(t)
	p.global = &options.GlobalOptions{
		ProjectDir: p.global.ProjectDir, TempDirName: p.global.TempDirName,
		ProjectName: fmt.Sprintf("teachart-hooks-%s-%d-%d", name, os.Getpid(), time.Now().UnixNano()%1e6),
	}
	t.Cleanup(func() {
		out, err := exec.Command("docker", "compose", "-p", p.global.ProjectName, "down", "--volumes", "--remove-orphans", "--timeout", "1").CombinedOutput()
		assert.NoError(t, err, string(out))
	})
	return &dockerProject{p, writePackageChart(t, map[string]string{
		"Chart.yaml":         "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml":        "version: v1\napp: web\nextra: false\npodIP: false\ncron: false\nsidecarOf: ''\njob: migrate\nmigrate: echo migrate $VERSION\n",
		"templates/all.yaml": dockerHooksChart,
	})}
}

func (p *dockerProject) run(construct commandConstructor, args ...string) (stderr string, err error) {
	cmd := construct(p.t.Context(), newInstallOptions(p.global))
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var errOut bytes.Buffer
	cmd.SetOut(&errOut)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return errOut.String(), err
}

func (p *dockerProject) container(service string) string {
	p.t.Helper()
	return dockerOutput(p.t, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+p.global.ProjectName,
		"--filter", "label=com.docker.compose.service="+service)
}

// state changes if the container is recreated, restarted, stopped or attached to another network.
func (p *dockerProject) state(service string) string {
	p.t.Helper()
	id := p.container(service)
	require.NotEmpty(p.t, id, service)
	return dockerOutput(p.t, "inspect", "-f", "{{.Id}} {{.State.Status}} {{.State.StartedAt}} {{range .NetworkSettings.Networks}}{{.NetworkID}}{{end}}", id)
}

func (p *dockerProject) subnet() string {
	p.t.Helper()
	return dockerOutput(p.t, "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}}{{end}}", p.global.ProjectName+"_default")
}

const waitForRelease = "migrate=while [ ! -e /go ]; do sleep 0.1; done; echo migrate $VERSION"

// startUpgrade returns once the container of the pre-upgrade Job runs. The channel gets the result.
func (p *dockerProject) startUpgrade(args ...string) <-chan error {
	p.t.Helper()
	result := make(chan error, 1)
	go func() {
		_, err := p.run(newUpgradeCmd, args...)
		result <- err
	}()
	require.Eventually(p.t, func() bool {
		select {
		case err := <-result:
			p.t.Errorf("the upgrade ended before the Job was released: %v", err)
			result <- err
			return true
		default:
		}
		id := p.container("migrate")
		return id != "" && dockerOutput(p.t, "inspect", "-f", "{{.State.Running}}", id) == "true"
	}, time.Minute, 200*time.Millisecond)
	return result
}

// TestUpgradeHooksOnDocker checks that Compose leaves the old containers alone while upgrade Jobs run.
func TestUpgradeHooksOnDocker(t *testing.T) {
	if out, err := exec.Command("docker", "info", "--format", "{{.OSType}}").Output(); err != nil || strings.TrimSpace(string(out)) != "linux" {
		t.Skip("needs a Docker engine with Linux containers")
	}
	for _, tc := range []struct {
		name    string
		upgrade []string
		network bool
		// renamed leaves none of the old services in the new version.
		renamed bool
	}{
		{name: "same network"},
		{name: "changed network", upgrade: []string{"--set", "podIP=true"}, network: true},
		{name: "changed network and all services renamed", upgrade: []string{"--set", "podIP=true,extra=false,app=site"}, renamed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newDockerProject(t, "run")
			_, err := p.run(newInstallCmd, "--dir", p.chart, "--set", "extra=true")
			require.NoError(t, err)
			require.Empty(t, p.container("migrate"))
			web, extra, seed, subnet := p.state("web"), p.state("extra"), p.state("web-seed"), p.subnet()
			require.Contains(t, web, " running ")

			script := waitForRelease
			if tc.renamed {
				script += "; exit 7"
			}
			result := p.startUpgrade(append(tc.upgrade, "--set", "version=v2", "--set-string", script)...)
			assert.Equal(t, web, p.state("web"))
			assert.Equal(t, extra, p.state("extra"))
			assert.Equal(t, subnet, p.subnet())
			dockerOutput(t, "exec", p.container("migrate"), "touch", "/go")
			err = <-result
			if tc.renamed {
				require.ErrorContains(t, err, "exited with code 7")
				assert.Equal(t, web, p.state("web"))
				assert.Equal(t, extra, p.state("extra"))
				return
			}
			require.NoError(t, err)

			assert.NotEqual(t, web, p.state("web"))
			assert.Contains(t, p.state("web"), " running ")
			assert.Equal(t, strings.Fields(seed)[:3], strings.Fields(p.state("web-seed"))[:3], "Jobs with only an install hook do not run again")
			assert.Equal(t, "migrate v2", dockerOutput(t, "logs", p.container("migrate")))
			assert.Equal(t, "report v2", dockerOutput(t, "logs", p.container("report")))
			if tc.network {
				assert.Equal(t, "10.213.0.0/16", p.subnet(), "kept containers of Jobs must not hold back the new network")
			} else {
				assert.Equal(t, subnet, p.subnet())
			}

			migrate := p.state("migrate")
			_, err = p.run(newRollbackCmd)
			require.NoError(t, err)
			assert.Contains(t, p.state("web"), " running ")
			assert.Contains(t, p.state("extra"), " running ")
			assert.Equal(t, strings.Fields(migrate)[:3], strings.Fields(p.state("migrate"))[:3])
		})
	}

	for _, tc := range []struct{ name, job string }{
		{"sidecar of an install Job", "web-seed"},
		{"sidecar of a pre-upgrade Job", "migrate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newDockerProject(t, "sidecar")
			sidecar := tc.job + "-init-proxy"
			_, err := p.run(newInstallCmd, "--dir", p.chart, "--set", "sidecarOf="+tc.job)
			require.NoError(t, err)
			var before string
			if tc.job == "web-seed" {
				before = p.state(sidecar)
			}
			_, err = p.run(newUpgradeCmd, "--set", "version=v2")
			require.NoError(t, err)
			assert.Contains(t, p.state(sidecar), " running ")
			if before != "" {
				assert.Equal(t, before, p.state(sidecar))
			}

			_, err = p.run(newUpgradeCmd, "--set", "version=v3,podIP=true", "--timeout", "1")
			require.NoError(t, err)
			assert.Contains(t, p.state("web"), " running ")
			assert.Equal(t, "10.213.0.0/16", p.subnet())
			assert.Contains(t, p.state(sidecar), " exited ")
		})
	}

	t.Run("sidecar of a renamed Job", func(t *testing.T) {
		p := newDockerProject(t, "renamed")
		_, err := p.run(newInstallCmd, "--dir", p.chart)
		require.NoError(t, err)
		_, err = p.run(newUpgradeCmd, "--set", "job=migrate-v2,sidecarOf=migrate-v2")
		require.NoError(t, err)
		web, sidecar := p.state("web"), p.state("migrate-v2-init-proxy")
		require.Contains(t, sidecar, " running ")

		upgrade := []string{"--set", "job=migrate-v3,sidecarOf=migrate-v3,podIP=true", "--timeout", "1"}
		_, err = p.run(newUpgradeCmd, append(upgrade, "--remove-orphans=false")...)
		require.ErrorContains(t, err, "these containers still use it: "+p.global.ProjectName+"-migrate-v2-init-proxy-1. ")
		assert.Equal(t, web, p.state("web"))
		assert.Equal(t, sidecar, p.state("migrate-v2-init-proxy"))
		assert.Empty(t, p.container("migrate-v3"), "the upgrade must fail before its Jobs run")

		_, err = p.run(newUpgradeCmd, upgrade...)
		require.NoError(t, err)
		assert.Contains(t, p.state("web"), " running ")
		assert.Equal(t, "10.213.0.0/16", p.subnet())
		assert.Empty(t, p.container("migrate-v2-init-proxy"))
	})

	t.Run("running CronJob task", func(t *testing.T) {
		p := newDockerProject(t, "cron")
		t.Cleanup(func() {
			ids := dockerOutput(t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+p.global.ProjectName)
			if ids != "" {
				dockerOutput(t, append([]string{"rm", "-f"}, strings.Fields(ids)...)...)
			}
		})
		_, err := p.run(newInstallCmd, "--dir", p.chart, "--set", "cron=true,sidecarOf=migrate")
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			id := p.container("tick")
			return id != "" && dockerOutput(t, "inspect", "-f", "{{.State.Running}}", id) == "true"
		}, 2*time.Minute, time.Second)
		_, err = p.run(newUpgradeCmd, "--set", "podIP=true")
		require.NoError(t, err)
		assert.Equal(t, "10.213.0.0/16", p.subnet())
		assert.Contains(t, p.state("web"), " running ")
		assert.Contains(t, p.state("tick-scheduler"), " running ")

		manual := p.global.ProjectName + "-manual"
		dockerOutput(t, "compose", "-p", p.global.ProjectName, "-f", filepath.Join(p.path(), "compose.yaml"), "run", "-d", "--no-deps", "--name", manual, "tick")
		web, migrate := p.state("web"), p.state("migrate")
		_, err = p.run(newUpgradeCmd, "--set", "podIP=false")
		require.ErrorContains(t, err, "these containers still use it: "+manual+". ")
		assert.Equal(t, web, p.state("web"))
		assert.Equal(t, migrate, p.state("migrate"), "the upgrade must fail before its Jobs run")
	})

	t.Run("interrupt", func(t *testing.T) {
		p := newDockerProject(t, "interrupt")
		_, err := p.run(newInstallCmd, "--dir", p.chart)
		require.NoError(t, err)
		web := p.state("web")

		// main exits at once on an interrupt that it still receives.
		handledByMain := make(chan os.Signal, 1)
		signal.Notify(handledByMain, os.Interrupt)
		defer signal.Stop(handledByMain)
		result := p.startUpgrade("--set", "version=v2", "--set-string", waitForRelease, "--timeout", "1")
		self, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, self.Signal(os.Interrupt))
		err = <-result
		require.ErrorContains(t, err, "pre-upgrade Job default/migrate failed: interrupted")
		requireNoticeLast(t, err)
		assert.Empty(t, handledByMain)
		assert.Contains(t, p.state("migrate"), " exited ")
		assert.Equal(t, web, p.state("web"))
		assert.Empty(t, p.container("report"))
		record, err := release.Read(p.path())
		require.NoError(t, err)
		assert.Equal(t, 1, record.Revision)
	})

	t.Run("failure and timeout", func(t *testing.T) {
		p := newDockerProject(t, "fail")
		_, err := p.run(newInstallCmd, "--dir", p.chart)
		require.NoError(t, err)
		web := p.state("web")

		_, err = p.run(newUpgradeCmd, "--set", "version=v2,migrate=exit 7")
		require.ErrorContains(t, err, `pre-upgrade Job default/migrate failed: service "migrate" exited with code 7`)
		requireNoticeLast(t, err)
		assert.Equal(t, web, p.state("web"))

		_, err = p.run(newUpgradeCmd, "--set", "version=v2", "--set-string", waitForRelease, "--wait-timeout", "2", "--timeout", "1")
		require.ErrorContains(t, err, "not finished after 2s")
		assert.Contains(t, p.state("migrate"), " exited ")
		assert.Equal(t, web, p.state("web"))
		record, err := release.Read(p.path())
		require.NoError(t, err)
		assert.Equal(t, 1, record.Revision)
	})
}
