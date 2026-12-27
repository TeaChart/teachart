// Copyright © 2026 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/release"
	"gopkg.in/yaml.v3"
)

const startedJobsNotice = "upgrade Jobs have already run. Their changes, such as database migrations, are not undone"

var errJob = errors.New(`service "zero" exited with code 7`)

func hookTestChart(t *testing.T) string {
	t.Helper()
	return writePackageChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml": "message: default\nsecret: hush\nboth: false\n",
		"templates/_job.tpl": `{{- define "job" }}
---
apiVersion: batch/v1
kind: Job
metadata:
  name: {{ .name }}
  {{- with .hook }}
  annotations: {helm.sh/hook: "{{ . }}", helm.sh/hook-weight: "{{ $.weight }}"}
  {{- end }}
spec:
  template:
    spec:
      restartPolicy: Never
      {{- if .init }}
      initContainers: [{name: prepare, image: busybox}]
      {{- end }}
      containers:
        - name: {{ .name }}
          image: busybox
          {{- if .secret }}
          env: [{name: TOKEN, valueFrom: {secretKeyRef: {name: hook-token, key: token}}}]
          volumeMounts: [{name: token, mountPath: /token}]
          {{- end }}
      {{- if .secret }}
      volumes: [{name: token, secret: {secretName: hook-token}}]
      {{- end }}
{{- end }}
`,
		"templates/all.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers: [{name: web, image: nginx, env: [{name: MESSAGE, value: "{{ .Values.message }}"}]}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: worker}
spec:
  selector: {matchLabels: {app: worker}}
  template:
    metadata: {labels: {app: worker}}
    spec:
      containers: [{name: worker, image: nginx}]
---
apiVersion: v1
kind: Secret
metadata: {name: hook-token, annotations: {helm.sh/hook: pre-upgrade}}
stringData: {token: "{{ .Values.secret }}"}
{{- include "job" (dict "name" "a-last" "hook" "pre-upgrade" "weight" "5") }}
{{- include "job" (dict "name" "zero" "hook" "pre-upgrade" "weight" "none" "secret" true) }}
{{- include "job" (dict "name" "early" "hook" "pre-install,pre-upgrade" "weight" "-5") }}
{{- include "job" (dict "name" "seed" "hook" "pre-install" "weight" "0") }}
{{- include "job" (dict "name" "welcome" "hook" "post-install" "weight" "0") }}
{{- include "job" (dict "name" "done" "hook" "post-upgrade" "weight" "0" "init" true) }}
{{- include "job" (dict "name" "plain") }}
{{- if .Values.both }}
{{- include "job" (dict "name" "both" "hook" "pre-upgrade,post-upgrade" "weight" "1") }}
{{- end }}
`,
	})
}

var upgradeEvents = []string{"job early", "job zero", "job a-last", "up", "job done"}

func installedHooks(t *testing.T, args ...string) *testProject {
	t.Helper()
	p := newTestProject(t)
	p.mustRun(newInstallCmd, append([]string{"--dir", hookTestChart(t), "--set", "message=v1"}, args...)...)
	p.client.events, p.client.jobs = nil, nil
	return p
}

func (p *testProject) failJob(name string) {
	p.client.runJob = func(_ context.Context, job string) (bool, error) {
		if job == name {
			return true, errJob
		}
		return true, nil
	}
}

func requireNoticeLast(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	lines := strings.Split(err.Error(), "\n")
	assert.Contains(t, lines[len(lines)-1], startedJobsNotice)
	assert.Equal(t, 1, strings.Count(err.Error(), startedJobsNotice))
}

func TestUpgradeRunsHooks(t *testing.T) {
	p := installedHooks(t)
	pending := func() {
		assert.Equal(t, 1, p.record().Revision)
		assert.Equal(t, []string{"2 Upgrade pending", "1 Install deployed"}, p.states())
	}
	p.client.runJob = func(context.Context, string) (bool, error) {
		pending()
		return true, nil
	}
	p.client.up = func() error {
		pending()
		return nil
	}
	p.mustRun(newUpgradeCmd, "--set", "message=v2", "--pull", "always", "--wait", "--wait-timeout", "9", "--timeout", "3", "--quiet-pull")
	assert.Equal(t, upgradeEvents, p.client.events)
	assert.Equal(t, 2, p.record().Revision)
	assert.Equal(t, []string{"2 Upgrade deployed", "1 Install deployed"}, p.states())

	require.Len(t, p.client.jobs, 4)
	for i, want := range [][]string{{"early"}, {"zero"}, {"a-last"}, {"done", "done-init-prepare"}} {
		project := p.client.jobs[i]
		assert.ElementsMatch(t, want, project.ServiceNames())
		assert.Contains(t, project.DisabledServices, "web", "Compose must not treat other containers as orphans")
		for name, service := range project.Services {
			assert.Equal(t, "always", service.PullPolicy, name)
			assert.Equal(t, "demo", service.Labels[compose.LabelChart], name)
			for dependency := range service.DependsOn {
				assert.Contains(t, want, dependency, name)
			}
		}
	}
	assert.Equal(t, 9*time.Second, p.client.jobOptions.Timeout)
	assert.Equal(t, 3*time.Second, *p.client.jobOptions.StopTimeout)
	assert.True(t, p.client.jobOptions.QuietPull)

	assert.ElementsMatch(t, []string{"web", "worker", "plain"}, p.client.project.ServiceNames())
	for name, service := range p.client.project.Services {
		assert.Empty(t, service.DependsOn, name)
	}
	for _, name := range []string{"early", "zero", "a-last", "done", "done-init-prepare", "seed", "welcome"} {
		assert.Contains(t, p.client.project.DisabledServices, name, "Compose must not treat containers of Jobs as orphans")
	}

	p.client.events, p.client.runJob, p.client.up = nil, nil, nil
	p.mustRun(newUpgradeCmd, "--set", "both=true", "--scale", "zero=2")
	assert.Equal(t, []string{"job early", "job zero", "job both", "job a-last", "up", "job done", "job both"}, p.client.events)
	zero := p.client.jobs[5].Services["zero"]
	assert.Equal(t, 2, zero.GetScale())
}

func TestPreUpgradeHookFails(t *testing.T) {
	p := installedHooks(t)
	p.failJob("zero")
	_, _, err := p.run(newUpgradeCmd, "--set", "message=v2")
	require.ErrorIs(t, err, errJob)
	assert.ErrorContains(t, err, `pre-upgrade Job default/zero failed: service "zero" exited with code 7`)
	assert.ErrorContains(t, err, "run `teachart rollback` to return to revision 1")
	requireNoticeLast(t, err)
	assert.Equal(t, []string{"job early", "job zero"}, p.client.events)
	assert.Equal(t, 1, p.record().Revision)
	assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())

	p.client.runJob = func(context.Context, string) (bool, error) { return false, errJob }
	_, _, err = p.run(newUpgradeCmd)
	require.ErrorIs(t, err, errJob)
	assert.NotContains(t, err.Error(), startedJobsNotice)

	p.client.events, p.client.runJob = nil, nil
	p.mustRun(newUpgradeCmd)
	assert.Equal(t, upgradeEvents, p.client.events)
}

func TestPostUpgradeHookFails(t *testing.T) {
	p := installedHooks(t)
	p.failJob("done")
	_, _, err := p.run(newUpgradeCmd, "--set", "message=v2")
	require.ErrorIs(t, err, errJob)
	assert.ErrorContains(t, err, "post-upgrade Job default/done failed: ")
	requireNoticeLast(t, err)
	assert.Equal(t, upgradeEvents, p.client.events)
	assert.Equal(t, 1, p.record().Revision)
	assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())

	p.client.runJob = nil
	requireNoticeLast(t, p.failUp(newUpgradeCmd))
}

func TestInstallHooksDoNotRerun(t *testing.T) {
	t.Setenv("COMPOSE_PROFILES", convert.UpgradeProfile)
	p := newTestProject(t)
	p.mustRun(newInstallCmd, "--dir", hookTestChart(t))
	assert.Equal(t, []string{"up"}, p.client.events)
	assert.ElementsMatch(t, []string{"web", "worker", "plain", "early", "seed", "welcome"}, p.client.project.ServiceNames())
	assert.Contains(t, p.client.project.Services["web"].DependsOn, "seed")
	assert.Contains(t, p.client.project.Services["web"].DependsOn, "early")

	p.client.events = nil
	p.mustRun(newUpgradeCmd)
	assert.Equal(t, upgradeEvents, p.client.events)
	assert.ElementsMatch(t, []string{"web", "worker", "plain"}, p.client.project.ServiceNames())
}

func TestRollbackSkipsHooks(t *testing.T) {
	p := installedHooks(t)
	p.mustRun(newUpgradeCmd, "--set", "message=v2")
	p.client.events = nil
	p.mustRun(newRollbackCmd)
	assert.Equal(t, []string{"up"}, p.client.events)
	assert.ElementsMatch(t, []string{"web", "worker", "plain"}, p.client.project.ServiceNames())
	for name, service := range p.client.project.Services {
		assert.Empty(t, service.DependsOn, name)
	}
	assert.Equal(t, 3, p.record().Revision)
}

func TestRollbackLegacyHooks(t *testing.T) {
	p := installedHooks(t)
	p.editBaseline(func(entry *release.HistoryEntry) {
		file := baselineFile(t, entry, convert.ComposeFileName)
		var model map[string]any
		require.NoError(t, yaml.Unmarshal(file.Content, &model))
		services := model["services"].(map[string]any)
		for name, raw := range services {
			service := raw.(map[string]any)
			if profileOf(service) == convert.UpgradeProfile {
				delete(services, name)
				delete(entry.ServiceIdentities, name)
				continue
			}
			delete(service["x-kubernetes"].(map[string]any), "hook")
		}
		var err error
		file.Content, err = yaml.Marshal(model)
		require.NoError(t, err)
	})
	p.mustRun(newUpgradeCmd, "--set", "message=v2")

	p.client.events = nil
	p.mustRun(newRollbackCmd)
	assert.Equal(t, []string{"up"}, p.client.events)
	assert.ElementsMatch(t, []string{"web", "worker", "plain", "welcome"}, p.client.project.ServiceNames())
	assert.Empty(t, p.client.project.Services["web"].DependsOn)
	assert.Equal(t, []string{"3 Rollback to 1 deployed", "2 Upgrade deployed", "1 Install deployed"}, p.states())
}

func profileOf(service map[string]any) string {
	profiles, _ := service["profiles"].([]any)
	if len(profiles) == 0 {
		return ""
	}
	return profiles[0].(string)
}

func TestUpgradeHooksWithSelection(t *testing.T) {
	const onlyJobs = "only services of hook Jobs are selected"
	p := installedHooks(t)
	_, stderr := p.mustRun(newUpgradeCmd, "web")
	assert.Equal(t, []string{"job early", "job zero", "job a-last", "up"}, p.client.events)
	assert.Equal(t, []string{"web"}, p.client.selected)
	assert.Equal(t, []string{"web"}, p.client.project.ServiceNames())
	assert.Contains(t, stderr, "post-upgrade Jobs do not run because they are not in the service selection: default/done\n")
	assert.NotContains(t, stderr, onlyJobs)

	p.client.events = nil
	_, stderr = p.mustRun(newUpgradeCmd, "web", "done")
	assert.Equal(t, upgradeEvents, p.client.events)
	assert.Equal(t, []string{"web"}, p.client.selected)
	assert.NotContains(t, stderr, "NOTICE")

	p.client.events = nil
	_, stderr = p.mustRun(newUpgradeCmd, "done")
	assert.Equal(t, []string{"job early", "job zero", "job a-last", "job done"}, p.client.events)
	assert.Contains(t, stderr, onlyJobs)
	assert.Equal(t, 4, p.record().Revision)

	p.client.events = nil
	const noUp = "Execute docker compose up error: "
	for _, tc := range []struct {
		want string
		args []string
	}{
		{noUp + "no such service: typo", []string{"typo"}},
		{noUp + "no such service: typo", []string{"done", "typo"}},
		{noUp + `invalid --scale: unknown service "worker"`, []string{"web", "--scale", "worker=2"}},
		{noUp + `invalid --scale: unknown service "typo"`, []string{"--scale", "typo=2"}},
		{noUp + `invalid --scale: unknown service "worker"`, []string{"done", "--scale", "worker=2"}},
	} {
		err := p.requireUnchanged(newUpgradeCmd, append(tc.args, "--rollback-on-failure", "--set", "message=v3")...)
		assert.ErrorContains(t, err, tc.want)
	}
	assert.Empty(t, p.client.events)

	p = installedHooks(t, "web", "early")
	p.mustRun(newUpgradeCmd)
	p.client.services = []string{"web", "early", "seed", "zero", "a-last"}
	_, stderr = p.mustRun(newRollbackCmd)
	assert.Equal(t, []string{"web"}, p.client.selected)
	assert.Equal(t, []string{"web", "early"}, p.record().Services)
	assert.NotContains(t, stderr, "not in the service selection")
}

func TestUpgradeHooksNotStarted(t *testing.T) {
	p := installedHooks(t, "--set", "secret=hush-old")
	args := []string{"--set", "secret=hush-new,message=v2"}
	stdout, stderr := p.preview(args...)
	assert.Empty(t, p.client.events)
	assert.Contains(t, stdout, "MESSAGE: v2")
	assert.Contains(t, stdout, "TOKEN: '*** (new)'")
	assert.Regexp(t, `(?m)^files/\S*hook-token\S*: \w+ \(content hidden\)$`, stdout)
	assert.NotContains(t, stdout+stderr, "hush")

	_, stderr = p.mustRun(newUpgradeCmd, append(args, "--no-start")...)
	assert.Equal(t, []string{"up"}, p.client.events)
	assert.True(t, p.client.options.NoStart)
	assert.ElementsMatch(t, []string{"web", "worker", "plain"}, p.client.project.ServiceNames())
	assert.Contains(t, stderr, "NOTICE: these upgrade Jobs do not run because of --no-start: default/early, default/done, default/zero, default/a-last\n")
}

func TestHookJobsOfTwoNamespaces(t *testing.T) {
	entry := &release.HistoryEntry{ComposeFiles: []string{convert.ComposeFileName}, Files: []release.File{{
		Path: convert.ComposeFileName,
		Content: []byte(`services:
  first: {x-kubernetes: {hook: {job: z/a-job, types: [pre-upgrade]}}}
  second: {x-kubernetes: {hook: {job: a/b-job, types: [pre-upgrade]}}}
  third: {x-kubernetes: {hook: {job: b/b-job, types: [pre-upgrade]}}}
`),
	}}}
	entry.Release.Chart.DetectedType = "helm"
	jobs, err := loadHookJobs(entry)
	require.NoError(t, err)
	var names []string
	for _, job := range jobs {
		names = append(names, job.Job)
	}
	assert.Equal(t, []string{"z/a-job", "a/b-job", "b/b-job"}, names)
}

func TestInstallRejectsUpgradeJob(t *testing.T) {
	chart := hookTestChart(t)
	p := newTestProject(t)
	for _, service := range []string{"zero", "done-init-prepare"} {
		err := p.requireUnchanged(newInstallCmd, "--dir", chart, "web", service)
		assert.ErrorContains(t, err, `cannot install service "`+service+`": Job default/`)
		assert.ErrorContains(t, err, "runs only on upgrade")
	}
	assert.Empty(t, p.client.events)
	p.mustRun(newInstallCmd, "--dir", chart, "early")
	assert.Equal(t, []string{"up"}, p.client.events)
}

func TestUpgradeHookTimeout(t *testing.T) {
	for name, want := range map[string]error{"timeout": context.DeadlineExceeded, "cancelled": context.Canceled} {
		t.Run(name, func(t *testing.T) {
			p := installedHooks(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.client.runJob = func(jobCtx context.Context, job string) (bool, error) {
				if job != "zero" {
					return true, nil
				}
				assert.Equal(t, time.Second, p.client.jobOptions.Timeout)
				if want == context.Canceled {
					cancel()
				} else {
					var stop context.CancelFunc
					jobCtx, stop = context.WithTimeout(jobCtx, p.client.jobOptions.Timeout)
					defer stop()
				}
				<-jobCtx.Done()
				return true, jobCtx.Err()
			}
			opts := newInstallOptions(p.global)
			opts.newClient = p.client.connect
			cmd := newUpgradeCmd(ctx, opts)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			cmd.SetArgs([]string{"--wait-timeout", "1"})
			err := cmd.Execute()
			require.ErrorIs(t, err, want)
			requireNoticeLast(t, err)
			assert.Equal(t, []string{"job early", "job zero"}, p.client.events)
			assert.Equal(t, 1, p.record().Revision)
			assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())
		})
	}
}

func TestHookFailureAutoRollback(t *testing.T) {
	for _, job := range []string{"zero", "done"} {
		t.Run(job, func(t *testing.T) {
			p := installedHooks(t)
			want := p.generated()
			p.failJob(job)
			_, _, err := p.run(newUpgradeCmd, "--set", "message=v2", "--rollback-on-failure")
			require.ErrorIs(t, err, errJob)
			assert.ErrorContains(t, err, "rolled back to revision 1 (demo 1.0.0) as revision 3")
			requireNoticeLast(t, err)
			jobs := upgradeEvents[:slices.Index(upgradeEvents, "job "+job)+1]
			assert.Equal(t, slices.Concat(jobs, []string{"up"}), p.client.events)
			assert.Equal(t, []string{"3 Rollback to 1 deployed", "2 Upgrade failed", "1 Install deployed"}, p.states())
			assert.Equal(t, 3, p.record().Revision)
			assert.Equal(t, want, p.generated())
		})
	}

	t.Run("rollback fails", func(t *testing.T) {
		p := installedHooks(t)
		p.failJob("zero")
		p.client.upErr = errUp
		_, _, err := p.run(newUpgradeCmd, "--rollback-on-failure")
		require.ErrorIs(t, err, errJob)
		require.ErrorIs(t, err, errUp)
		assert.ErrorContains(t, err, "automatic rollback to revision 1 failed")
		requireNoticeLast(t, err)
		assert.Equal(t, []string{"3 Rollback to 1 failed", "2 Upgrade failed", "1 Install deployed"}, p.states())
	})
}

func TestPruneKeepsFilesOfIdleSidecars(t *testing.T) {
	p := newTestProject(t)
	p.mustRun(newInstallCmd, "--dir", helmTestChart(t), "--set", "message=v1")
	p.client.services = []string{"removed"}
	p.upgrade("v2")
	entry := p.entry(2)
	entry.ServiceNames = append(entry.ServiceNames, "proxy")
	hasOldFiles := func() bool {
		return slices.ContainsFunc(slices.Collect(maps.Keys(p.generated())), func(name string) bool { return strings.Contains(name, "conf-v1") })
	}
	require.True(t, hasOldFiles())

	p.client.services = []string{"web", "proxy"}
	opts := newInstallOptions(p.global)
	require.NoError(t, opts.pruneOutput(t.Context(), p.client, entry, []string{"proxy"}))
	assert.True(t, hasOldFiles())
	require.NoError(t, opts.pruneOutput(t.Context(), p.client, entry, nil))
	assert.False(t, hasOldFiles())
}
