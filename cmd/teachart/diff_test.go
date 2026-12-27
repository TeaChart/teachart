// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/diff"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

const noChanges = "No generated files would change.\n"

// projectState also covers modification times, which reveal files that were created and removed again.
func (p *testProject) projectState() map[string]string {
	p.t.Helper()
	state := snapshot(p.t, p.global.ProjectDir)
	for name := range state {
		info, err := os.Lstat(filepath.Join(p.global.ProjectDir, filepath.FromSlash(name)))
		require.NoError(p.t, err)
		state[name] += " " + info.ModTime().String()
	}
	return state
}

// withoutEffects checks that f changes no project files and does not create a Compose client.
func (p *testProject) withoutEffects(f func()) {
	p.t.Helper()
	client, before := p.client, p.projectState()
	p.client = &fakeCompose{}
	defer func() { p.client = client }()
	f()
	require.Equal(p.t, before, p.projectState())
	require.Equal(p.t, &fakeCompose{}, p.client)
}

// preview runs both commands, which must agree.
func (p *testProject) preview(args ...string) (stdout, stderr string) {
	p.t.Helper()
	p.withoutEffects(func() {
		stdout, stderr = p.mustRun(newDiffCmd, args...)
		dryRunOut, dryRunErr := p.mustRun(newUpgradeCmd, append(slices.Clone(args), "--dry-run")...)
		require.Equal(p.t, stdout, dryRunOut)
		require.Equal(p.t, stderr, dryRunErr)
	})
	return stdout, stderr
}

func (p *testProject) previewError(args ...string) error {
	p.t.Helper()
	var err error
	p.withoutEffects(func() {
		var stdout, dryRunOut string
		var dryRunErr error
		stdout, _, err = p.run(newDiffCmd, args...)
		require.Error(p.t, err)
		require.Empty(p.t, stdout)
		dryRunOut, _, dryRunErr = p.run(newUpgradeCmd, append(slices.Clone(args), "--dry-run")...)
		require.EqualError(p.t, dryRunErr, err.Error())
		require.Empty(p.t, dryRunOut)
	})
	return err
}

// editBaseline changes the saved files of revision 1, which must be the current one.
func (p *testProject) editBaseline(edit func(*release.HistoryEntry)) {
	p.t.Helper()
	entry := p.entry(1)
	edit(entry)
	require.NoError(p.t, release.WriteHistory(p.path(), entry))
}

func baselineFile(t *testing.T, entry *release.HistoryEntry, path string) *release.File {
	t.Helper()
	i := slices.IndexFunc(entry.Files, func(f release.File) bool { return f.Path == path })
	require.GreaterOrEqual(t, i, 0, "%s is not in the history", path)
	return &entry.Files[i]
}

func addChartFile(t *testing.T, chart, name, content string) {
	t.Helper()
	path := filepath.Join(chart, filepath.FromSlash(name))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func helmEnvChart(t *testing.T) string {
	t.Helper()
	return writePackageChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml": "message: default\n",
		"templates/all.yaml": `apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  containers: [{name: web, image: nginx, env: [{name: MESSAGE, value: "{{ .Values.message }}"}]}]
`,
	})
}

func TestDiffMatchesUpgradeDryRun(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, old string
		chart               func(*testing.T) string
	}{
		{"teachart", "name: demo\nversion: 9.0.0\n", "0.1.0", teaTestChart},
		{"helm", "apiVersion: v2\nname: demo\nversion: 9.0.0\n", "1.0.0", helmTestChart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart := tc.chart(t)
			p := newTestProject(t).installed(chart, "v1")
			addChartFile(t, chart, "Chart.yaml", tc.metadata)
			stdout, _ := p.preview("--set", "message=v2")
			assert.Contains(t, stdout, "v1")
			assert.Contains(t, stdout, "v2")

			p.upgrade("v2")
			before, after := p.entry(1), p.entry(2)
			var want bytes.Buffer
			changed, err := diff.Write(&want,
				diff.Side{Files: before.Files, ComposeFiles: before.ComposeFiles, Helm: isHelmRelease(&before.Release)},
				diff.Side{Files: after.Files, ComposeFiles: after.ComposeFiles, Helm: isHelmRelease(&after.Release)},
				diff.Options{OldLabel: "revision 1", NewLabel: "upgrade", OutputDir: p.path(), ProjectDir: p.global.ProjectDir})
			require.NoError(t, err)
			require.True(t, changed)
			assert.Equal(t, fmt.Sprintf("Comparing revision 1 (demo %s) with demo 9.0.0\n\n%s", tc.old, want.String()), stdout)
			for _, file := range after.Files {
				path := p.path(filepath.FromSlash(file.Path))
				if file.Mode&os.ModeSymlink != 0 {
					target, err := os.Readlink(path)
					require.NoError(t, err)
					assert.Equal(t, string(file.Content), target, file.Path)
					continue
				}
				content, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, string(file.Content), string(content), file.Path)
			}

			stdout, _ = p.preview()
			assert.Equal(t, "Comparing revision 2 (demo 9.0.0) with demo 9.0.0\n\n"+noChanges, stdout)
		})
	}
}

func TestDiffHelp(t *testing.T) {
	help := func(command string) string {
		out, err := executeRoot(t, command, "--help")
		require.NoError(t, err)
		return strings.Join(strings.Fields(out), " ")
	}
	diffHelp, upgradeHelp := help("diff"), help("upgrade")

	var flags []string
	NewDiffCmd(t.Context(), &options.GlobalOptions{}).Flags().VisitAll(func(f *pflag.Flag) {
		flags = append(flags, f.Name)
		assert.Contains(t, diffHelp, "--"+f.Name)
		assert.Contains(t, upgradeHelp, "--"+f.Name)
	})
	assert.ElementsMatch(t, []string{
		"version", "commit", "reset-values", "show-secrets", "username", "password", "private-key",
		"namespace", "kube-version", "publish-all", "strict",
		"ingress", "ingress-http-port", "ingress-https-port",
		"values", "set", "set-string", "set-file", "set-json", "set-literal",
	}, flags)
	for _, out := range []string{diffHelp, upgradeHelp} {
		assert.Contains(t, out, "cannot find every secret, so check the output before sharing it")
		assert.Contains(t, out, "Unlike `helm upgrade --dry-run`, which prints the full output, only differences are printed")
		assert.Contains(t, out, "`teachart template`")
		assert.Contains(t, out, "without changing the project directory or containers")
		assert.Contains(t, out, "Fetching the chart may update the chart cache or repository checkout outside the project directory.")
	}
	assert.Contains(t, upgradeHelp, "Only the syntax of deployment flags such as --pull or --scale is checked. They have no effect on the preview")
	assert.Regexp(t, `--dry-run(\[=true\|false\])? [^-]*Deployment flags have no effect`, upgradeHelp)
	assert.NotContains(t, diffHelp, "--pull")

	_, err := executeRoot(t, "diff", "web")
	require.ErrorContains(t, err, `unknown command "web"`)
	_, err = executeRoot(t, "diff", "--no-start")
	require.ErrorContains(t, err, "unknown flag: --no-start")
}

func TestShowSecretsRequiresDryRun(t *testing.T) {
	const message = "--show-secrets requires --dry-run"
	p := newTestProject(t)
	require.EqualError(t, p.requireUnchanged(newUpgradeCmd, "--show-secrets"), message)
	p.installed(teaTestChart(t), "v1")
	p.withoutEffects(func() {
		require.EqualError(t, p.requireUnchanged(newUpgradeCmd, "--show-secrets", "--set", "message=v2"), message)
	})
}

func TestDryRunSelectedServices(t *testing.T) {
	const notice = "the upgrade deploys only these services and their dependencies: web\n"
	chart := teaTestChart(t)
	p := newTestProject(t).installed(chart, "v1")
	full, stderr := p.preview("--set", "message=v2")
	assert.NotContains(t, stderr, "NOTICE")
	for _, name := range []string{"extra.yaml", "start.sh", "www/index.html"} {
		assert.Contains(t, full, "--- "+name+" (revision 1)\n+++ "+name+" (upgrade)\n")
	}
	p.withoutEffects(func() {
		stdout, stderr := p.mustRun(newUpgradeCmd, "web", "--dry-run", "--set", "message=v2")
		assert.Equal(t, full, stdout)
		assert.Contains(t, stderr, notice)

		stdout, stderr = p.mustRun(newUpgradeCmd, "--dry-run", "--set", "message=v2", "--scale", "web=3", "--pull", "always", "--no-start")
		assert.Equal(t, full, stdout)
		assert.Empty(t, stderr)
		_, _, err := p.run(newUpgradeCmd, "--dry-run", "--pull", "sometimes")
		assert.ErrorContains(t, err, "invalid value for --pull")
	})

	recorded := newTestProject(t)
	recorded.mustRun(newInstallCmd, "--dir", chart, "web")
	_, stderr = recorded.preview()
	assert.Contains(t, stderr, notice)
}

func TestDryRunRollbackOnFailure(t *testing.T) {
	p := newTestProject(t).installed(teaTestChart(t), "v1")
	for _, project := range []string{"demo", "other"} {
		p.global.ProjectName = project
		p.withoutEffects(func() {
			args := []string{"--dry-run", "--set", "message=v2"}
			wantOut, wantErr := p.mustRun(newUpgradeCmd, args...)
			stdout, stderr := p.mustRun(newUpgradeCmd, append(args, "--rollback-on-failure")...)
			assert.Contains(t, stdout, "v2")
			assert.Equal(t, wantOut, stdout)
			assert.Equal(t, wantErr, stderr)
		})
	}
}

func TestDiffHasNoSideEffects(t *testing.T) {
	for _, tc := range []struct {
		name, tampered string
		chart          func(*testing.T) string
	}{
		{"teachart", "www/index.html", teaTestChart},
		{"helm", "compose.yaml", helmTestChart},
		{"helm without links", "compose.yaml", helmEnvChart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
			p := newTestProject(t).installed(tc.chart(t), "v1")
			require.NoError(t, os.WriteFile(p.path(filepath.FromSlash(tc.tampered)), []byte("tampered"), 0o644))
			chmodDirs(t, p.global.ProjectDir, 0o555)
			t.Cleanup(func() { chmodDirs(t, p.global.ProjectDir, 0o755) })

			stdout, _ := p.preview("--set", "message=v2")
			assert.Regexp(t, `(?m)^-.*v1`, stdout)
			assert.Regexp(t, `(?m)^\+.*v2`, stdout)
			assert.NotContains(t, stdout, "tampered")
			unchanged, _ := p.preview()
			assert.Contains(t, unchanged, noChanges)

			before := p.projectState()
			for _, args := range [][]string{{"diff"}, {"upgrade", "--dry-run"}} {
				out, err := p.root(append(args, "--set", "message=v2")...)
				require.NoError(t, err)
				assert.Contains(t, out, stdout)
			}
			assert.Equal(t, before, p.projectState())
		})
	}
}

func chmodDirs(t *testing.T, dir string, mode fs.FileMode) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		return os.Chmod(path, mode)
	}))
}

func TestDiffFileChanges(t *testing.T) {
	t.Run("teachart", func(t *testing.T) {
		t.Setenv("GREETING_TEXT", "resolved")
		chart := writePackageChart(t, map[string]string{
			"Chart.yaml":  "name: demo\nversion: 1.0.0\n",
			"values.yaml": "level: old\n",
			"templates/compose.yaml": `services:
  web:
    image: busybox
    environment:
      GREETING: ${GREETING_TEXT}
      LEVEL: {{ .Values.level }}
`,
			"templates/added.conf":   "{{ if eq .Values.level \"new\" }}added\n{{ end }}",
			"templates/app.conf":     "level={{ .Values.level }}\n",
			"templates/logo.bin":     "\x00{{ .Values.level }}",
			"templates/removed.conf": "{{ if eq .Values.level \"old\" }}removed\n{{ end }}",
			"templates/run.sh":       "echo hi\n",
		})
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart)
		p.editBaseline(func(entry *release.HistoryEntry) { baselineFile(t, entry, "run.sh").Mode = 0o644 })
		stdout, _ := p.preview("--set", "level=new")
		assert.Equal(t, `Comparing revision 1 (demo 1.0.0) with demo 1.0.0

--- /dev/null
+++ added.conf (upgrade)
@@ -0,0 +1 @@
+added

--- app.conf (revision 1)
+++ app.conf (upgrade)
@@ -1 +1 @@
-level=old
+level=new

--- compose.yaml (revision 1)
+++ compose.yaml (upgrade)
@@ -3,4 +3,4 @@
     image: busybox
     environment:
       GREETING: ${GREETING_TEXT}
-      LEVEL: old
+      LEVEL: new

logo.bin: changed (binary content)

--- removed.conf (revision 1)
+++ /dev/null
@@ -1 +0,0 @@
-removed

run.sh: mode changed from 0644 to 0755
`, stdout)
	})

	t.Run("helm link", func(t *testing.T) {
		p := newTestProject(t)
		if !convert.SymlinksSupported(p.global.ProjectDir) {
			t.Skip("requires symbolic links")
		}
		p.installed(helmTestChart(t), "v1")
		var link release.File
		p.editBaseline(func(entry *release.HistoryEntry) {
			i := slices.IndexFunc(entry.Files, func(f release.File) bool { return f.Mode&os.ModeSymlink != 0 })
			require.GreaterOrEqual(t, i, 0)
			link = entry.Files[i]
			entry.Files[i].Content = []byte("old-target")
		})
		stdout, _ := p.preview()
		assert.Equal(t, fmt.Sprintf("Comparing revision 1 (demo 1.0.0) with demo 1.0.0\n\n%s: link target changed from old-target to %s\n", link.Path, link.Content), stdout)
	})
}

func TestDiffMasksSecrets(t *testing.T) {
	newProject := func(t *testing.T) *testProject {
		chart := writePackageChart(t, map[string]string{
			"Chart.yaml": "name: demo\nversion: 1.0.0\n",
			"templates/compose.yaml": `services:
  web:
    image: busybox
    environment:
      ADMIN_PASSWORD: hush-same
      DB_PASSWORD: {{ .Values.secret }}
      db-passwd: {{ .Values.secret }}
      apiKey: {{ .Values.secret }}
      PrivateKey: {{ .Values.secret }}
      AUTH_TOKEN: {{ .Values.secret }}
      DATABASE_URL: postgres://admin:{{ .Values.secret }}@db/app
      LEVEL: {{ .Values.level }}
    secrets: [opaque]
  worker:
    image: busybox
    environment: ["CLIENT_SECRET={{ .Values.secret }}", "MODE={{ .Values.level }}"]
secrets:
  opaque: {file: '{{ .TeaChart.TempDir }}/files/opaque.txt'}
`,
			"templates/extra.yaml":       "services: {web: {labels: {level: '{{ .Values.level }}'}}}\n",
			"templates/files/opaque.txt": "{{ .Values.secret }}\n",
			"templates/app.conf": `log_level={{ .Values.level }}
admin_password=hush-same
db_password={{ .Values.secret }}
origin=https://user:{{ .Values.secret }}@example.org/
`,
			"templates/key.txt": "level {{ .Values.level }}\n-----BEGIN PRIVATE KEY-----\n{{ .Values.secret }}\n-----END PRIVATE KEY-----\n",
		})
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart, "--set", "secret=hush-old,level=info")
		return p
	}
	args := []string{"--set", "secret=hush-new,level=debug"}

	t.Run("names and origins", func(t *testing.T) {
		p := newProject(t)
		masked, stderr := p.preview(args...)
		assert.NotContains(t, masked+stderr, "hush")
		for _, name := range []string{"DB_PASSWORD", "db-passwd", "apiKey", "PrivateKey", "AUTH_TOKEN"} {
			assert.Contains(t, masked, "-      "+name+": '*** (old)'\n")
			assert.Contains(t, masked, "+      "+name+": '*** (new)'\n")
		}
		assert.Contains(t, masked, "       ADMIN_PASSWORD: '***'\n")
		assert.Regexp(t, `(?m)^-      DATABASE_URL: .*postgres://admin:\*\*\* \(old\)@db/app`, masked)
		assert.Regexp(t, `(?m)^\+ .*CLIENT_SECRET=\*\*\* \(new\)`, masked)
		assert.Contains(t, masked, "-      LEVEL: info\n")
		assert.Contains(t, masked, "+      LEVEL: debug\n")
		assert.Contains(t, masked, "-log_level=info\n")
		assert.Contains(t, masked, " admin_password=***\n")
		assert.Contains(t, masked, "-db_password=*** (old)\n")
		assert.Contains(t, masked, "+db_password=*** (new)\n")
		assert.Contains(t, masked, "https://user:*** (old)@example.org/")
		assert.Contains(t, masked, "--- key.txt (revision 1)\n")
		assert.Contains(t, masked, "\nfiles/opaque.txt: changed (content hidden)\n")

		shown, _ := p.preview(append(args, "--show-secrets")...)
		assert.NotContains(t, shown, "***")
		assert.NotContains(t, shown, "content hidden")
		assert.Contains(t, shown, "       ADMIN_PASSWORD: hush-same\n")
		assert.Contains(t, shown, "-      DB_PASSWORD: hush-old\n")
		assert.Contains(t, shown, "+      DB_PASSWORD: hush-new\n")
		assert.Contains(t, shown, "--- files/opaque.txt (revision 1)\n+++ files/opaque.txt (upgrade)\n@@ -1 +1 @@\n-hush-old\n+hush-new\n")
		assert.Contains(t, shown, " -----BEGIN PRIVATE KEY-----\n-hush-old\n+hush-new\n")
	})

	t.Run("invalid YAML", func(t *testing.T) {
		p := newProject(t)
		p.editBaseline(func(entry *release.HistoryEntry) {
			baselineFile(t, entry, "extra.yaml").Content = []byte("services: [hush-old\n")
		})
		masked, stderr := p.preview(args...)
		assert.NotContains(t, masked+stderr, "hush")
		assert.Contains(t, masked, "\nextra.yaml: changed (content hidden: ")
		shown, _ := p.preview(append(args, "--show-secrets")...)
		assert.Contains(t, shown, "-services: [hush-old\n")
	})
}

func TestDiffMasksHelmSecretEnv(t *testing.T) {
	for name, plain := range map[string]string{"from a Secret before": "false", "plain before": "true"} {
		t.Run(name, func(t *testing.T) {
			chart := writePackageChart(t, map[string]string{
				"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
				"templates/all.yaml": `apiVersion: v1
kind: Secret
metadata: {name: greeting}
stringData: {text: "{{ .Values.secret }}"}
---
apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  containers:
    - name: web
      image: nginx
      args: ['$(GREETING)']
      envFrom: [{prefix: OPT_, secretRef: {name: greeting}}]
      env:
        - name: GREETING
          {{- if .Values.plain }}
          value: "{{ .Values.secret }}"
          {{- else }}
          valueFrom: {secretKeyRef: {name: greeting, key: text}}
          {{- end }}
        - {name: LINE, value: 'say $(GREETING)'}
        - {name: MODE, value: "{{ .Values.mode }}"}
      volumeMounts: [{name: greeting, mountPath: /greeting}]
  volumes: [{name: greeting, secret: {secretName: greeting}}]
`,
			})
			p := newTestProject(t)
			p.mustRun(newInstallCmd, "--dir", chart, "--set", "secret=hush-old,mode=slow,plain="+plain)
			args := []string{"--set", "secret=hush-new,mode=fast,plain=false"}

			masked, stderr := p.preview(args...)
			assert.NotContains(t, masked+stderr, "hush")
			for _, want := range []string{
				"-      GREETING: '*** (old)'\n", "+      GREETING: '*** (new)'\n",
				"-      OPT_text: '*** (old)'\n", "+      OPT_text: '*** (new)'\n",
				" value: '*** (old)'\n", " value: '*** (new)'\n",
				"-      MODE: slow\n", "+      MODE: fast\n",
			} {
				assert.Contains(t, masked, want)
			}
			assert.Regexp(t, `(?m)^files/secret-greeting\S*: \w+ \(content hidden\)$`, masked)

			shown, _ := p.preview(append(args, "--show-secrets")...)
			for _, want := range []string{
				"-      GREETING: hush-old\n", "+      GREETING: hush-new\n",
				"-      LINE: say hush-old\n", "+      LINE: say hush-new\n",
				" value: hush-old\n", " value: hush-new\n",
			} {
				assert.Contains(t, shown, want)
			}
			assert.NotContains(t, shown, "***")
		})
	}
}

func TestDiffOutputStreams(t *testing.T) {
	p := newTestProject(t)
	p.mustRun(newInstallCmd, helmChartDir)
	stdout, stderr := p.preview("--set", "web.configValue=new-config")
	assert.True(t, strings.HasPrefix(stdout, "Comparing revision 1 (helm-chart 0.1.0) with helm-chart 0.1.0\n\n--- "), stdout)
	assert.Contains(t, stdout, "new-config")
	assert.NotContains(t, stdout, "WARNING")
	assert.Contains(t, stderr, "WARNING: ")
	assert.NotContains(t, stderr, "new-config")

	stdout, stderr = p.preview()
	assert.Equal(t, "Comparing revision 1 (helm-chart 0.1.0) with helm-chart 0.1.0\n\n"+noChanges, stdout)
	assert.Contains(t, stderr, "WARNING: ")
}

func TestDiffReportsUpgradeErrors(t *testing.T) {
	pod := func(name string) string {
		return "apiVersion: v1\nkind: Pod\nmetadata: {name: " + name + "}\nspec: {containers: [{name: " + name + ", image: nginx}]}\n"
	}
	for _, tc := range []struct {
		name, want string
		chart      func(*testing.T) string
		services   []string
		edit       func(t *testing.T, chart string)
		args       []string
	}{
		{name: "teachart rendering", want: "broken chart", chart: teaTestChart, args: []string{"--set", "broken=true"}},
		{name: "helm rendering", want: "broken chart", chart: helmTestChart, edit: func(t *testing.T, chart string) {
			addChartFile(t, chart, "templates/broken.yaml", `{{ fail "broken chart" }}`)
		}},
		{name: "strict", want: "--strict: 1 kind(s)", chart: helmTestChart, edit: func(t *testing.T, chart string) {
			addChartFile(t, chart, "templates/account.yaml", "apiVersion: v1\nkind: ServiceAccount\nmetadata: {name: web}\n")
		}, args: []string{"--strict"}},
		{name: "history path", want: "conflicts with the release history", chart: teaTestChart, edit: func(t *testing.T, chart string) {
			addChartFile(t, chart, "templates/teachart-history/x", "content")
		}},
		{name: "record path", want: "conflicts with the release record", chart: teaTestChart, edit: func(t *testing.T, chart string) {
			addChartFile(t, chart, "templates/"+release.FileName, "content")
		}},
		{name: "missing service", want: "no such service: web", chart: helmTestChart, services: []string{"web"}, edit: func(t *testing.T, chart string) {
			addChartFile(t, chart, "templates/all.yaml", pod("api"))
		}},
		{name: "missing chart", want: "chart source changed: recorded local", chart: teaTestChart, edit: func(t *testing.T, chart string) {
			require.NoError(t, os.RemoveAll(chart))
		}},
		{name: "commit of a local chart", want: "--commit requires a git chart source", chart: teaTestChart, args: []string{"--commit", "abc123"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart := tc.chart(t)
			p := newTestProject(t)
			p.mustRun(newInstallCmd, append([]string{"--dir", chart}, tc.services...)...)
			if tc.edit != nil {
				tc.edit(t, chart)
			}
			err := p.previewError(tc.args...)
			require.ErrorContains(t, err, tc.want)
			require.EqualError(t, p.requireUnchanged(newUpgradeCmd, tc.args...), err.Error())
		})
	}
}

func TestDiffBaseline(t *testing.T) {
	t.Run("not installed", func(t *testing.T) {
		err := newTestProject(t).previewError()
		require.ErrorIs(t, err, release.ErrNotFound)
		assert.ErrorContains(t, err, "run teachart install first")
	})

	t.Run("missing", func(t *testing.T) {
		chart := teaTestChart(t)
		p := newTestProject(t).installed(chart, "v1")
		p.upgrade("v2")
		require.NoError(t, os.Remove(p.entryPath(2)))
		err := p.previewError("--set", "message=v3")
		for _, want := range []string{"revision 2 has no saved generated files", "next successful upgrade", "`teachart template`"} {
			assert.ErrorContains(t, err, want)
		}
		p.upgrade("v3")
		stdout, _ := p.preview("--set", "message=v4")
		assert.Contains(t, stdout, "Comparing revision 3 ")
		assert.Regexp(t, `(?m)^-.*v3`, stdout)
		assert.Regexp(t, `(?m)^\+.*v4`, stdout)
	})

	for name, tc := range map[string]struct{ content, reason string }{
		"corrupt": {"{bad", "invalid character"},
		"newer":   {`{"schemaVersion":2}`, "unsupported schemaVersion 2"},
	} {
		t.Run(name, func(t *testing.T) {
			chart := teaTestChart(t)
			p := newTestProject(t).installed(chart, "v1")
			p.upgrade("v2")
			require.NoError(t, os.WriteFile(p.entryPath(2), []byte(tc.content), 0o600))
			require.NoError(t, os.RemoveAll(chart))
			err := p.previewError()
			assert.ErrorContains(t, err, "the saved generated files of revision 2 cannot be read")
			assert.ErrorContains(t, err, tc.reason)
		})
	}

	for _, status := range []release.Status{release.StatusFailed, release.StatusPending} {
		t.Run("latest "+string(status), func(t *testing.T) {
			p := newTestProject(t).installed(teaTestChart(t), "v1")
			_ = p.failUp(newUpgradeCmd, "--set", "message=v2")
			p.requireMessage("v2")
			entry := p.entry(2)
			entry.Status = status
			require.NoError(t, release.WriteHistory(p.path(), entry))

			stdout, stderr := p.preview("--set", "message=v3")
			assert.Contains(t, stdout, "Comparing revision 1 ")
			assert.Regexp(t, `(?m)^-.*v1`, stdout)
			assert.NotContains(t, stdout, "v2")
			assert.Contains(t, stderr, "NOTICE: the latest upgrade (revision 2) failed or was interrupted")
			assert.Contains(t, stderr, "files on disk and containers may come from it")
		})
	}
}
