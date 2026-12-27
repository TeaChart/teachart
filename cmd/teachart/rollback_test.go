// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/repo"
)

var errUp = errors.New("port is already allocated")

type testProject struct {
	t      *testing.T
	global *options.GlobalOptions
	client *fakeCompose
}

func newTestProject(t *testing.T) *testProject {
	t.Helper()
	return &testProject{
		t:      t,
		global: &options.GlobalOptions{ProjectDir: t.TempDir(), ProjectName: "demo", TempDirName: "generated"},
		client: &fakeCompose{},
	}
}

type commandConstructor func(context.Context, *installOptions) *cobra.Command

func (p *testProject) run(construct commandConstructor, args ...string) (stdout, stderr string, err error) {
	p.t.Helper()
	opts := newInstallOptions(p.global)
	opts.newClient = p.client.connect
	cmd := construct(p.t.Context(), opts)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{}, args...))
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func (p *testProject) mustRun(construct commandConstructor, args ...string) (stdout, stderr string) {
	p.t.Helper()
	stdout, stderr, err := p.run(construct, args...)
	require.NoError(p.t, err)
	return stdout, stderr
}

func (p *testProject) installed(chart, message string) *testProject {
	p.t.Helper()
	p.mustRun(newInstallCmd, "--dir", chart, "--set", "message="+message)
	return p
}

func (p *testProject) upgrade(message string) {
	p.t.Helper()
	p.mustRun(newUpgradeCmd, "--set", "message="+message)
}

func (p *testProject) failUp(construct commandConstructor, args ...string) error {
	p.t.Helper()
	p.client.upErr = errUp
	_, _, err := p.run(construct, args...)
	p.client.upErr = nil
	require.ErrorIs(p.t, err, errUp)
	return err
}

func (p *testProject) root(args ...string) (string, error) {
	p.t.Helper()
	return executeRoot(p.t, append(args, "--project-directory", p.global.ProjectDir, "--temp-dir-name", p.global.TempDirName, "-p", p.global.ProjectName)...)
}

func (p *testProject) path(elem ...string) string {
	return filepath.Join(append([]string{p.global.GetTempDir()}, elem...)...)
}

func (p *testProject) entryPath(revision int) string {
	return p.path(release.HistoryDirName, fmt.Sprintf("%d.json", revision))
}

func (p *testProject) record() *release.Release {
	p.t.Helper()
	r, err := release.Read(p.path())
	require.NoError(p.t, err)
	return r
}

func (p *testProject) entry(revision int) *release.HistoryEntry {
	p.t.Helper()
	e, err := release.ReadHistory(p.path(), revision)
	require.NoError(p.t, err)
	return e
}

// states lists revision, operation and stored status from new to old.
func (p *testProject) states() []string {
	p.t.Helper()
	history, err := release.LoadHistory(p.path())
	require.NoError(p.t, err)
	require.Empty(p.t, history.Unreadable)
	var states []string
	for _, e := range history.Entries {
		states = append(states, fmt.Sprintf("%d %s %s", e.Release.Revision, describeOperation(e), e.Status))
	}
	return states
}

func (p *testProject) requireMessage(want string) {
	p.t.Helper()
	content, err := os.ReadFile(p.path("www", "index.html"))
	require.NoError(p.t, err)
	require.Equal(p.t, want, string(content))
}

// requireUnchanged runs a command that must fail before it changes any file or container.
func (p *testProject) requireUnchanged(construct commandConstructor, args ...string) error {
	p.t.Helper()
	before, ups := snapshot(p.t, p.path()), p.client.ups
	_, _, err := p.run(construct, args...)
	require.Error(p.t, err)
	require.Equal(p.t, before, snapshot(p.t, p.path()))
	require.Equal(p.t, ups, p.client.ups)
	return err
}

func (p *testProject) generated() map[string]string {
	p.t.Helper()
	return snapshot(p.t, p.path(), release.FileName, release.HistoryDirName)
}

// snapshot maps every file and link in dir to its mode and content, except the top-level names in skip.
func snapshot(t *testing.T, dir string, skip ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return files
	}
	require.NoError(t, filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		if slices.Contains(skip, rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var content string
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			content, err = os.Readlink(name)
		case info.Mode().IsRegular():
			var data []byte
			data, err = os.ReadFile(name)
			content = string(data)
		}
		files[filepath.ToSlash(rel)] = info.Mode().String() + " " + content
		return err
	}))
	return files
}

func teaTestChart(t *testing.T) string {
	t.Helper()
	return writePackageChart(t, map[string]string{
		"Chart.yaml":  "name: demo\nversion: 0.1.0\nappVersion: '1.0'\n",
		"values.yaml": "message: default\nbroken: false\n",
		"templates/compose.yaml": `services:
  web:
    image: busybox
    depends_on: [db]
    volumes: ['{{ .TeaChart.TempDir }}/www/index.html:/www/index.html']
  db: {image: busybox}
  worker: {image: busybox}
`,
		"templates/extra.yaml":     "services:\n  web:\n    environment: {MESSAGE: '{{ .Values.message }}'}\n",
		"templates/www/index.html": `{{ if .Values.broken }}{{ fail "broken chart" }}{{ end }}{{ .Values.message }}`,
		"templates/start.sh":       "echo {{ .Values.message }}\n",
	})
}

func helmTestChart(t *testing.T) string {
	t.Helper()
	return writePackageChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml": "message: default\n",
		"templates/all.yaml": `apiVersion: v1
kind: ConfigMap
metadata: {name: "conf-{{ .Values.message }}"}
data: {index.html: "{{ .Values.message }}", run.sh: "echo {{ .Values.message }}"}
---
apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  containers: [{name: web, image: nginx, volumeMounts: [{name: conf, mountPath: /conf}]}]
  volumes:
    - name: conf
      configMap:
        name: "conf-{{ .Values.message }}"
        items: [{key: index.html, path: index.html}, {key: run.sh, path: run.sh, mode: 493}]
`,
	})
}

func TestHistoryExcludesCredentials(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("HELM_REPOSITORY_CACHE", cache)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(cache, "repositories.yaml"))
	repository := t.TempDir()
	_, err := helmchart.Package(teaTestChart(t), repository)
	require.NoError(t, err)
	index, err := repo.IndexDirectory(repository, "")
	require.NoError(t, err)
	require.NoError(t, index.WriteFile(filepath.Join(repository, "index.yaml"), 0644))
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	defer server.Close()

	p := newTestProject(t)
	auth := []string{"--username", "sample-user", "--password", "sample-password", "--private-key", "sample-key"}
	repoURL := strings.Replace(server.URL, "://", "://url-user:url-password@", 1)
	p.mustRun(newInstallCmd, append([]string{"demo", "--repo", repoURL, "--set", "message=private-value"}, auth...)...)
	p.mustRun(newUpgradeCmd, auth...)
	p.mustRun(newRollbackCmd)
	require.Equal(t, []string{"3 Rollback to 1 deployed", "2 Upgrade deployed", "1 Install deployed"}, p.states())

	secrets := []string{"sample-user", "sample-password", "sample-key", "url-user", "url-password"}
	for revision := 1; revision <= 3; revision++ {
		raw, err := os.ReadFile(p.entryPath(revision))
		require.NoError(t, err)
		e := p.entry(revision)
		require.Equal(t, server.URL, e.Release.Chart.RepoURL)
		content := string(raw)
		for _, file := range e.Files {
			content += string(file.Content)
		}
		for _, secret := range secrets {
			assert.NotContains(t, content, secret)
		}
	}
	out, err := p.root("history")
	require.NoError(t, err)
	for _, secret := range append(secrets, "private-value") {
		assert.NotContains(t, out, secret)
	}
}

func TestUpgradeWithoutHistory(t *testing.T) {
	setup := func(t *testing.T) *testProject {
		p := newTestProject(t)
		require.NoError(t, os.MkdirAll(p.path(), 0755))
		record := fmt.Sprintf(`{"schemaVersion":1,"project":"demo","revision":1,"installedAt":"2026-01-02T03:04:05Z","updatedAt":"2026-01-02T03:04:05Z",`+
			`"chart":{"ref":%q,"dir":true,"source":"local","repoURL":"","chartType":"auto","detectedType":"teachart","version":"latest","commit":"","resolvedCommit":"","name":"demo","chartVersion":"0.1.0","appVersion":"1.0"},`+
			`"helm":{"namespace":"default","kubeVersion":"","publishAll":false,"strict":false},"services":null,"values":{"message":"old"}}`, teaTestChart(t))
		require.NoError(t, os.WriteFile(release.Path(p.path()), []byte(record), 0600))
		return p
	}

	t.Run("success", func(t *testing.T) {
		p := setup(t)
		out, err := p.root("history")
		require.NoError(t, err)
		assert.Contains(t, out, "The history starts with the next upgrade")
		out, _ = p.root("status")
		assert.Contains(t, out, "Revision: 1\n")
		assert.NotContains(t, out, "Latest operation")

		_, stderr := p.mustRun(newUpgradeCmd)
		assert.Contains(t, stderr, "NOTICE: revision 1 has no history")
		p.requireMessage("old")
		assert.Equal(t, []string{"2 Upgrade deployed"}, p.states())
		r := p.record()
		assert.Equal(t, 2, r.Revision)
		assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), r.InstalledAt.UTC())
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd), release.ErrNoRollbackTarget)
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd, "1"), release.ErrRevisionNotFound)

		_, stderr = p.mustRun(newUpgradeCmd, "--set", "message=newer")
		assert.NotContains(t, stderr, "NOTICE")
		p.mustRun(newRollbackCmd)
		p.requireMessage("old")
	})
	t.Run("failure", func(t *testing.T) {
		p := setup(t)
		before, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		err = p.failUp(newUpgradeCmd, "--set", "message=new")
		assert.ErrorContains(t, err, "there is no revision to roll back to, run `teachart upgrade` to redeploy the recorded revision 1")
		after, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		assert.Equal(t, before, after)
		assert.Equal(t, []string{"2 Upgrade failed"}, p.states())
		out, _ := p.root("status")
		assert.Contains(t, out, "Latest operation: revision 2 failed\n")
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd), release.ErrNoRollbackTarget)
	})
}

func TestDeployHistory(t *testing.T) {
	chart := teaTestChart(t)

	t.Run("success", func(t *testing.T) {
		p := newTestProject(t)
		p.client.up = func() error {
			assert.Equal(t, []string{"1 Install pending"}, p.states())
			p.requireMessage("v1")
			assert.NoFileExists(t, release.Path(p.path()))
			return nil
		}
		p.installed(chart, "v1")
		assert.Equal(t, 1, p.client.ups)
		assert.Equal(t, []string{"1 Install deployed"}, p.states())
		r, e := p.record(), p.entry(1)
		assert.Equal(t, 1, r.Revision)
		assert.True(t, r.UpdatedAt.Equal(e.Release.UpdatedAt))
		assert.True(t, filepath.IsAbs(e.TempDir))
		out, _ := p.root("status")
		assert.NotContains(t, out, "Latest operation")
	})

	t.Run("up fails", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		before, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		err = p.failUp(newUpgradeCmd, "--set", "message=v2")
		assert.ErrorContains(t, err, errUp.Error()+"\nrun `teachart rollback` to return to revision 1")
		assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())
		after, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		assert.Equal(t, before, after)
		p.requireMessage("v2")
		out, _ := p.root("status")
		assert.Contains(t, out, "Revision: 1\n")
		assert.Contains(t, out, "Latest operation: revision 2 failed, run `teachart rollback` to return to revision 1\n")

		p.mustRun(newUpgradeCmd)
		p.requireMessage("v1")
		assert.Equal(t, []string{"3 Upgrade deployed", "2 Upgrade failed", "1 Install deployed"}, p.states())
		assert.Equal(t, 3, p.record().Revision)
		out, _ = p.root("status")
		assert.NotContains(t, out, "Latest operation")
	})

	t.Run("first install fails", func(t *testing.T) {
		p := newTestProject(t)
		err := p.failUp(newInstallCmd, "--dir", chart)
		assert.NotContains(t, err.Error(), "teachart rollback")
		assert.NotContains(t, err.Error(), "teachart upgrade")
		assert.Equal(t, []string{"1 Install failed"}, p.states())
		assert.NoFileExists(t, release.Path(p.path()))
		out, err := p.root("history")
		require.NoError(t, err)
		assert.Regexp(t, `(?m)^1 .* failed .* Install$`, out)
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd), release.ErrNoRollbackTarget)
	})

	t.Run("render fails", func(t *testing.T) {
		p := newTestProject(t)
		require.ErrorContains(t, p.requireUnchanged(newInstallCmd, "--dir", chart, "--set", "broken=true"), "broken chart")
		assert.NoDirExists(t, p.path())
		p.installed(chart, "v1")
		require.ErrorContains(t, p.requireUnchanged(newUpgradeCmd, "--set", "message=v2,broken=true"), "broken chart")
	})

	t.Run("history is not writable", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		require.NoError(t, os.RemoveAll(release.HistoryPath(p.path())))
		if err := os.Symlink("missing", release.HistoryPath(p.path())); err != nil {
			t.Skip("this host cannot create symbolic links")
		}
		require.ErrorContains(t, p.requireUnchanged(newUpgradeCmd, "--set", "message=v2"), "refusing to write history")
	})

	t.Run("generated file is not writable", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		require.NoError(t, os.Remove(p.path("start.sh")))
		require.NoError(t, os.Mkdir(p.path("start.sh"), 0755))
		_, _, err := p.run(newUpgradeCmd, "--set", "message=v2")
		require.ErrorContains(t, err, "Write compose project error")
		assert.ErrorContains(t, err, "to return to revision 1")
		assert.Equal(t, 1, p.client.ups)
		assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())
		assert.Equal(t, 1, p.record().Revision)
	})

	t.Run("record is not writable", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		p.client.up = func() error {
			require.NoError(t, os.Remove(release.Path(p.path())))
			return os.MkdirAll(filepath.Join(release.Path(p.path()), "child"), 0755)
		}
		_, _, err := p.run(newUpgradeCmd, "--set", "message=v2")
		require.ErrorContains(t, err, "Write release record error")
		assert.ErrorContains(t, err, "to return to revision 1")
		assert.Equal(t, []string{"2 Upgrade failed", "1 Install deployed"}, p.states())
	})

	t.Run("interrupted after writing the record", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		e := p.entry(1)
		e.Status = release.StatusPending
		require.NoError(t, release.WriteHistory(p.path(), e))
		out, _ := p.root("status")
		assert.NotContains(t, out, "Latest operation")
		p.upgrade("v2")
		assert.Equal(t, []string{"2 Upgrade deployed", "1 Install deployed"}, p.states())
		p.mustRun(newRollbackCmd)
		p.requireMessage("v1")
	})

	t.Run("retention after failures", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		for range release.MaxHistory + 1 {
			_ = p.failUp(newUpgradeCmd)
		}
		states := p.states()
		assert.Len(t, states, release.MaxHistory)
		assert.Equal(t, "12 Upgrade failed", states[0])
		assert.Equal(t, "1 Install deployed", states[len(states)-1])
	})
}

func TestRollbackRestoresFiles(t *testing.T) {
	t.Run("teachart", func(t *testing.T) {
		chart := teaTestChart(t)
		p := newTestProject(t).installed(chart, "v1")
		want := p.generated()
		target := p.entry(1)
		target.ComposeFiles = []string{"extra.yaml", "compose.yaml"}
		require.NoError(t, release.WriteHistory(p.path(), target))
		before, err := os.ReadFile(p.entryPath(1))
		require.NoError(t, err)

		p.upgrade("v2")
		require.NotEqual(t, want, p.generated())
		mounted, err := os.Stat(p.path("www", "index.html"))
		require.NoError(t, err)
		script, err := os.Stat(p.path("start.sh"))
		require.NoError(t, err)
		require.NoError(t, os.Chmod(p.path("start.sh"), script.Mode().Perm()&^0111))
		require.NoError(t, os.RemoveAll(chart))

		p.client.up = func() error {
			assert.Equal(t, want, p.generated())
			assert.Equal(t, []string{p.path("extra.yaml"), p.path("compose.yaml")}, p.client.projectOptions.ConfigPaths)
			assert.Equal(t, p.global.ProjectDir, p.client.projectOptions.ProjectDir)
			assert.Equal(t, "3 Rollback to 1 pending", p.states()[0])
			assert.Equal(t, 2, p.record().Revision)
			return nil
		}
		stdout, _ := p.mustRun(newRollbackCmd)
		assert.Equal(t, "Rolled back to revision 1 as revision 3. Data in volumes was not restored.\n", stdout)
		assert.Equal(t, 3, p.client.ups)
		assert.Equal(t, want, p.generated())
		restored, err := os.Stat(p.path("www", "index.html"))
		require.NoError(t, err)
		assert.True(t, os.SameFile(mounted, restored), "a container that mounts the file must see the change")
		assert.Equal(t, target.ComposeFiles, p.entry(3).ComposeFiles)
		assert.Equal(t, target.Files, p.entry(3).Files)
		after, err := os.ReadFile(p.entryPath(1))
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	t.Run("helm", func(t *testing.T) {
		chart := helmTestChart(t)
		p := newTestProject(t)
		p.client.services = []string{"web"}
		p.installed(chart, "v1")
		want := p.generated()
		if convert.SymlinksSupported(p.path()) {
			assert.True(t, slices.ContainsFunc(p.entry(1).Files, func(f release.File) bool { return f.Mode&os.ModeSymlink != 0 }))
		}
		p.upgrade("v2")
		upgraded := p.generated()
		require.NotEqual(t, want, upgraded)
		for name := range upgraded {
			assert.NotContains(t, name, "conf-v1")
		}
		require.NoError(t, os.RemoveAll(chart))

		p.client.up = func() error {
			got := p.generated()
			for name, content := range want {
				assert.Equal(t, content, got[name], name)
			}
			assert.Equal(t, []string{p.path("compose.yaml")}, p.client.projectOptions.ConfigPaths)
			assert.Equal(t, p.path(), p.client.projectOptions.ProjectDir)
			return nil
		}
		p.mustRun(newRollbackCmd)
		assert.Equal(t, want, p.generated())
		assert.Equal(t, []string{"3 Rollback to 1 deployed", "2 Upgrade deployed", "1 Install deployed"}, p.states())
	})
}

func TestReinstallRevision(t *testing.T) {
	chart := teaTestChart(t)
	t.Run("after a success", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		p.upgrade("v2")
		p.mustRun(newInstallCmd, "--dir", chart)
		r := p.record()
		assert.Equal(t, 3, r.Revision)
		assert.Empty(t, r.Values)
		assert.Equal(t, r.UpdatedAt, r.InstalledAt)
		assert.Equal(t, []string{"3 Install deployed", "2 Upgrade deployed", "1 Install deployed"}, p.states())
		p.mustRun(newRollbackCmd)
		p.requireMessage("v2")
	})
	t.Run("record without history", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		r := p.record()
		r.Revision = 5
		require.NoError(t, release.Write(p.path(), r))
		require.NoError(t, os.RemoveAll(release.HistoryPath(p.path())))
		p.installed(chart, "v2")
		assert.Equal(t, 1, p.record().Revision)
		assert.Equal(t, []string{"1 Install deployed"}, p.states())
	})
	t.Run("after a failed first install", func(t *testing.T) {
		p := newTestProject(t)
		_ = p.failUp(newInstallCmd, "--dir", chart)
		p.installed(chart, "v1")
		assert.Equal(t, 1, p.record().Revision)
		assert.Equal(t, []string{"1 Install deployed"}, p.states())
	})
	t.Run("unreadable record", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		require.NoError(t, os.WriteFile(release.Path(p.path()), []byte("{bad"), 0600))
		p.installed(chart, "v2")
		assert.Equal(t, 2, p.record().Revision)
	})
}

func TestRollbackTarget(t *testing.T) {
	chart := teaTestChart(t)
	threeRevisions := func(t *testing.T) *testProject {
		p := newTestProject(t).installed(chart, "v1")
		p.upgrade("v2")
		p.upgrade("v3")
		return p
	}

	t.Run("previous and named", func(t *testing.T) {
		p := threeRevisions(t)
		installedAt, target := p.record().InstalledAt, p.entry(2).Release
		p.mustRun(newRollbackCmd)
		p.requireMessage("v2")
		r := p.record()
		assert.Equal(t, 4, r.Revision)
		assert.True(t, installedAt.Equal(r.InstalledAt))
		assert.True(t, r.UpdatedAt.After(target.UpdatedAt))
		assert.True(t, r.UpdatedAt.Equal(p.entry(4).Release.UpdatedAt))
		assert.Equal(t, target.Chart, r.Chart)
		assert.Equal(t, target.Helm, r.Helm)
		assert.Equal(t, target.Services, r.Services)
		assert.Equal(t, map[string]any{"message": "v2"}, r.Values)

		p.mustRun(newRollbackCmd)
		p.requireMessage("v3")
		assert.Equal(t, 5, p.record().Revision)
		p.mustRun(newRollbackCmd, "1")
		p.requireMessage("v1")
		assert.Equal(t, 6, p.record().Revision)
		p.mustRun(newUpgradeCmd)
		p.requireMessage("v1")
		assert.Equal(t, []string{
			"7 Upgrade deployed", "6 Rollback to 1 deployed", "5 Rollback to 3 deployed", "4 Rollback to 2 deployed",
			"3 Upgrade deployed", "2 Upgrade deployed", "1 Install deployed",
		}, p.states())
		out, err := p.root("history")
		require.NoError(t, err)
		assert.Regexp(t, `(?m)^7 +\S+Z  deployed `, out)
		assert.Regexp(t, `(?m)^6 +\S+Z  superseded .* Rollback to 1$`, out)
	})

	t.Run("after a failed upgrade", func(t *testing.T) {
		p := threeRevisions(t)
		_ = p.failUp(newUpgradeCmd, "--set", "message=v4")
		p.mustRun(newRollbackCmd)
		p.requireMessage("v3")
		assert.Equal(t, "5 Rollback to 3 deployed", p.states()[0])
		assert.Equal(t, 5, p.record().Revision)
		out, _ := p.root("status")
		assert.NotContains(t, out, "Latest operation")
	})

	t.Run("retry a failed rollback", func(t *testing.T) {
		p := threeRevisions(t)
		err := p.failUp(newRollbackCmd, "1")
		assert.ErrorContains(t, err, "to return to revision 1")
		assert.Equal(t, 3, p.record().Revision)
		assert.Equal(t, "4 Rollback to 1 failed", p.states()[0])
		p.mustRun(newRollbackCmd)
		p.requireMessage("v1")
		assert.Equal(t, "5 Rollback to 1 deployed", p.states()[0])
	})

	t.Run("interrupted upgrade", func(t *testing.T) {
		p := threeRevisions(t)
		_ = p.failUp(newUpgradeCmd, "--set", "message=v4")
		e := p.entry(4)
		e.Status = release.StatusPending
		require.NoError(t, release.WriteHistory(p.path(), e))
		out, _ := p.root("status")
		assert.Contains(t, out, "Latest operation: revision 4 was interrupted, run `teachart rollback` to return to revision 3\n")
		p.mustRun(newRollbackCmd)
		p.requireMessage("v3")
	})

	t.Run("no target", func(t *testing.T) {
		p := newTestProject(t)
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd), release.ErrNotFound)
		_, err := p.root("history")
		require.ErrorIs(t, err, release.ErrNotFound)
		p.installed(chart, "v1")
		require.ErrorIs(t, p.requireUnchanged(newRollbackCmd), release.ErrNoRollbackTarget)
	})

	t.Run("unavailable revision", func(t *testing.T) {
		p := threeRevisions(t)
		_ = p.failUp(newUpgradeCmd)
		for _, revision := range []string{"0", "-1", "+1", "01", "1.0", "abc", "", "99", "99999999999999999999", "4"} {
			err := p.requireUnchanged(newRollbackCmd, "--", revision)
			assert.ErrorContains(t, err, "teachart history", "revision %q", revision)
		}
		_ = p.requireUnchanged(newRollbackCmd, "1", "2")
	})
}

func TestRollbackServices(t *testing.T) {
	t.Run("selection", func(t *testing.T) {
		chart := teaTestChart(t)
		p := newTestProject(t)
		p.client.services = []string{"web", "db"}
		p.mustRun(newInstallCmd, "--dir", chart, "--set", "message=v1", "web")
		p.upgrade("v2")
		_, stderr := p.mustRun(newRollbackCmd)
		p.requireMessage("v1")
		assert.Equal(t, []string{"web"}, p.client.selected)
		assert.ElementsMatch(t, []string{"web", "db"}, p.client.project.ServiceNames())
		assert.Equal(t, []string{"web"}, p.record().Services)
		assert.NotContains(t, stderr, "NOTICE")

		p.client.services = []string{"worker", "web", "db", "worker"}
		p.mustRun(newInstallCmd, "--dir", chart, "web", "worker")
		_, stderr = p.mustRun(newRollbackCmd)
		assert.Equal(t, []string{"web"}, p.client.selected)
		assert.Contains(t, stderr, "revision 3: worker. Run `teachart uninstall worker`")

		p.client.listErr = errors.New("daemon is gone")
		stdout, stderr := p.mustRun(newRollbackCmd, "1")
		assert.Contains(t, stdout, "Rolled back to revision 1")
		assert.Contains(t, stderr, "WARNING: cannot check for services outside revision 1: daemon is gone")
	})

	t.Run("partial upgrade", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", teaTestChart(t), "--set", "message=v1", "web", "worker")
		p.mustRun(newUpgradeCmd, "--set", "message=v2", "web")
		assert.Equal(t, []string{"web"}, p.client.selected)
		want := p.generated()
		p.upgrade("v3")
		p.mustRun(newRollbackCmd)
		assert.Equal(t, []string{"web", "worker"}, p.client.selected)
		assert.Equal(t, []string{"web", "worker"}, p.record().Services)
		assert.Equal(t, want, p.generated())
	})

	t.Run("replicas", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", "testdata/upgrade-replicas", "--set", "count=1", "db")
		p.mustRun(newUpgradeCmd, "--set", "count=2")
		require.Equal(t, []string{"db-0", "db-1"}, p.client.selected)
		owners := p.record().VolumeOwners
		require.NotEqual(t, p.entry(1).Release.VolumeOwners, owners)

		p.mustRun(newRollbackCmd)
		assert.Equal(t, []string{"db"}, p.client.selected)
		assert.Equal(t, owners, p.record().VolumeOwners)

		_, stderr := p.mustRun(newRollbackCmd)
		assert.Equal(t, 1, strings.Count(stderr, "remapped recorded service selection from db to db-0, db-1"))
		assert.Equal(t, []string{"db-0", "db-1"}, p.client.selected)
		r := p.record()
		assert.Equal(t, []string{"db"}, r.Services)
		assert.Equal(t, p.entry(2).Release.ServiceIdentities, r.ServiceIdentities)
		assert.Contains(t, p.entry(4).ServiceNames, "cache-1-server")

		p.client.upErr = errUp
		_, stderr, err := p.run(newUpgradeCmd, "db-0")
		require.ErrorIs(t, err, errUp)
		assert.ErrorContains(t, err, "run `teachart rollback` to return to revision 4")
		assert.NotContains(t, stderr, "remapped")
	})

	t.Run("missing service", func(t *testing.T) {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", "testdata/upgrade-replicas", "db")
		p.mustRun(newUpgradeCmd, "--set", "database=other", "web-api")
		require.Equal(t, []string{"db"}, p.record().Services)

		err := p.failUp(newUpgradeCmd, "web-api")
		assert.ErrorContains(t, err, "no such service: db, run `teachart history`")
		assert.ErrorContains(t, err, "`teachart rollback REVISION`")
		assert.NotContains(t, err.Error(), "run `teachart rollback`")
		out, _ := p.root("status")
		assert.Contains(t, out, "Latest operation: revision 3 failed\n")
		err = p.requireUnchanged(newRollbackCmd)
		assert.ErrorContains(t, err, "cannot roll back: revision 2 lacks a service of the recorded selection: no such service: db")

		first := p.entry(1)
		require.NoError(t, os.Remove(p.entryPath(1)))
		err = p.failUp(newUpgradeCmd, "web-api")
		assert.ErrorContains(t, err, "run `teachart upgrade SERVICE...` with services of the recorded revision 2")
		assert.NotContains(t, err.Error(), "teachart rollback")

		require.NoError(t, release.WriteHistory(p.path(), first))
		p.mustRun(newRollbackCmd, "1")
		assert.Equal(t, []string{"db"}, p.client.selected)
	})
}

func TestRollbackScaleFollowsPod(t *testing.T) {
	chart := writePackageChart(t, map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"templates/all.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 0
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      initContainers:
        - {name: migrate, image: busybox}
        - {name: proxy, image: busybox, restartPolicy: Always}
      containers: [{name: web, image: nginx}]
`,
	})
	p := newTestProject(t)
	p.mustRun(newInstallCmd, "--dir", chart)
	// Older versions of teachart recorded no scale for ordinary init containers.
	p.editBaseline(func(entry *release.HistoryEntry) {
		file := baselineFile(t, entry, convert.ComposeFileName)
		var model map[string]any
		require.NoError(t, yaml.Unmarshal(file.Content, &model))
		migrate := model["services"].(map[string]any)["web-init-migrate"].(map[string]any)
		delete(migrate, "scale")
		delete(migrate, "deploy")
		var err error
		file.Content, err = yaml.Marshal(model)
		require.NoError(t, err)
	})
	p.mustRun(newUpgradeCmd)

	p.mustRun(newRollbackCmd)
	assert.Equal(t, map[string]int{"web": 0, "web-init-migrate": 1, "web-init-proxy": 0}, serviceScales(p.client.project))

	p.mustRun(newRollbackCmd, "1", "--scale", "web=2")
	assert.Equal(t, map[string]int{"web": 2, "web-init-migrate": 1, "web-init-proxy": 2}, serviceScales(p.client.project))
}

func TestUpgradeRollbackOnFailure(t *testing.T) {
	failing := []string{"--set", "message=broken", "--rollback-on-failure"}

	for _, tc := range []struct {
		name, version string
		chart         func(*testing.T) string
	}{
		{"teachart", "0.1.0", teaTestChart},
		{"helm", "1.0.0", helmTestChart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProject(t)
			p.client.services = []string{"web"}
			p.installed(tc.chart(t), "v1")
			want, before := p.generated(), p.record()

			p.client.up = func() error {
				if p.client.ups == 2 {
					assert.NotEqual(t, want, p.generated())
					return errUp
				}
				assert.Equal(t, []string{"3 Rollback to 1 pending", "2 Upgrade failed", "1 Install deployed"}, p.states())
				return nil
			}
			stdout, stderr, err := p.run(newUpgradeCmd, failing...)
			require.ErrorIs(t, err, errUp)
			require.EqualError(t, err, "Execute docker compose up error: port is already allocated\n"+
				"upgrade to revision 2 failed, rolled back to revision 1 (demo "+tc.version+") as revision 3. Data in volumes was not restored")
			assert.Empty(t, stdout)
			assert.Equal(t, 1, strings.Count(stderr, "NOTICE: upgrade to revision 2 failed, rolling back to revision 1 (demo "+tc.version+")\n"))

			assert.Equal(t, 3, p.client.ups)
			assert.Equal(t, []string{"3 Rollback to 1 deployed", "2 Upgrade failed", "1 Install deployed"}, p.states())
			assert.Equal(t, want, p.generated())
			assert.Equal(t, p.entry(1).Files, p.entry(3).Files)
			after := p.record()
			assert.Equal(t, 3, after.Revision)
			assert.True(t, after.UpdatedAt.After(before.UpdatedAt))
			assert.Equal(t, before.Values, after.Values)
			assert.Equal(t, before.Chart, after.Chart)
			assert.Equal(t, before.Services, after.Services)
			assert.True(t, before.InstalledAt.Equal(after.InstalledAt))
		})
	}

	failOnce := func(p *testProject) error {
		p.t.Helper()
		upgrade := p.client.ups + 1
		p.client.up = func() error {
			if p.client.ups == upgrade {
				return errUp
			}
			return nil
		}
		_, _, err := p.run(newUpgradeCmd, failing...)
		p.client.up = nil
		require.ErrorIs(p.t, err, errUp)
		return err
	}

	t.Run("after a failed upgrade", func(t *testing.T) {
		p := newTestProject(t).installed(teaTestChart(t), "v1")
		p.upgrade("v2")
		_ = p.failUp(newUpgradeCmd, "--set", "message=v3")
		before := map[int]string{}
		for revision := 1; revision <= 3; revision++ {
			content, err := os.ReadFile(p.entryPath(revision))
			require.NoError(t, err)
			before[revision] = string(content)
		}

		assert.ErrorContains(t, failOnce(p), "upgrade to revision 4 failed, rolled back to revision 2 (demo 0.1.0) as revision 5")
		p.requireMessage("v2")
		assert.Equal(t, 5, p.record().Revision)
		assert.Equal(t, []string{
			"5 Rollback to 2 deployed", "4 Upgrade failed", "3 Upgrade failed", "2 Upgrade deployed", "1 Install deployed",
		}, p.states())
		for revision, want := range before {
			content, err := os.ReadFile(p.entryPath(revision))
			require.NoError(t, err)
			assert.Equal(t, want, string(content), "revision %d", revision)
		}
	})

	t.Run("full history", func(t *testing.T) {
		p := newTestProject(t).installed(teaTestChart(t), "v1")
		for range release.MaxHistory - 1 {
			p.upgrade("v2")
		}
		require.Len(t, p.states(), release.MaxHistory)

		assert.ErrorContains(t, failOnce(p), "rolled back to revision 10 (demo 0.1.0) as revision 12")
		p.requireMessage("v2")
		states := p.states()
		assert.LessOrEqual(t, len(states), release.MaxHistory)
		assert.Equal(t, "12 Rollback to 10 deployed", states[0])
		assert.Contains(t, states, "10 Upgrade deployed")
		assert.Equal(t, 12, p.record().Revision)
	})

	t.Run("partial upgrade", func(t *testing.T) {
		p := newTestProject(t).installed(teaTestChart(t), "v1")
		var selections, deployed [][]string
		p.client.up = func() error {
			selections = append(selections, p.client.selected)
			deployed = append(deployed, p.client.project.ServiceNames())
			if len(selections) == 1 {
				return errUp
			}
			return nil
		}
		_, _, err := p.run(newUpgradeCmd, append(failing, "web")...)
		require.ErrorIs(t, err, errUp)
		require.Len(t, selections, 2)
		assert.Equal(t, []string{"web"}, selections[0])
		assert.ElementsMatch(t, []string{"web", "db"}, deployed[0])
		assert.Empty(t, selections[1])
		assert.ElementsMatch(t, []string{"web", "db", "worker"}, deployed[1])
		assert.Empty(t, p.record().Services)
		p.requireMessage("v1")
	})
}

func TestUpgradeRollbackOnFailureFails(t *testing.T) {
	const hint = "run `teachart rollback` to return to revision 1"
	errRollback := errors.New("no such image")
	for _, tc := range []struct {
		name, reason string
		fail         func(*fakeCompose) error
		states       []string
	}{
		{"up", "Execute docker compose up error", func(c *fakeCompose) error {
			if c.ups == 2 {
				return errUp
			}
			return errRollback
		}, []string{"3 Rollback to 1 failed", "2 Upgrade failed", "1 Install deployed"}},
		{"client", "Create compose client error", func(c *fakeCompose) error {
			c.connectErr = errRollback
			return errUp
		}, []string{"2 Upgrade failed", "1 Install deployed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProject(t).installed(teaTestChart(t), "v1")
			before, err := os.ReadFile(release.Path(p.path()))
			require.NoError(t, err)

			p.client.up = func() error { return tc.fail(p.client) }
			stdout, _, err := p.run(newUpgradeCmd, "--set", "message=v2", "--rollback-on-failure")
			require.ErrorIs(t, err, errUp)
			require.ErrorIs(t, err, errRollback)
			require.EqualError(t, err, "Execute docker compose up error: port is already allocated\n"+
				"automatic rollback to revision 1 failed: "+tc.reason+": no such image\n"+
				"revision 1 is still the recorded revision, but its services may not be running. Data in volumes was not restored\n"+hint)
			assert.Empty(t, stdout)
			assert.Equal(t, tc.states, p.states())
			after, err := os.ReadFile(release.Path(p.path()))
			require.NoError(t, err)
			assert.Equal(t, before, after)

			p.client.up, p.client.connectErr = nil, nil
			stdout, _ = p.mustRun(newRollbackCmd)
			assert.Contains(t, stdout, "Rolled back to revision 1 as revision ")
			p.requireMessage("v1")
		})
	}
}

func TestUpgradeRollbackOnFailureBeforeChanges(t *testing.T) {
	errClient := errors.New("daemon is gone")
	for _, tc := range []struct {
		name, values, want string
		connectErr         error
	}{
		{"render", "message=v2,broken=true", "broken chart", nil},
		{"client", "message=v2", "Create compose client error: daemon is gone", errClient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProject(t).installed(teaTestChart(t), "v1")
			p.client.connectErr = tc.connectErr
			plain := p.requireUnchanged(newUpgradeCmd, "--set", tc.values)
			err := p.requireUnchanged(newUpgradeCmd, "--set", tc.values, "--rollback-on-failure")
			require.ErrorContains(t, err, tc.want)
			require.EqualError(t, err, plain.Error())
			if tc.connectErr != nil {
				require.ErrorIs(t, err, tc.connectErr)
			}
		})
	}
}

func TestUpgradeRollbackOnFailureUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*testing.T, *testProject)
	}{
		{"no history", "revision 1 has no history", func(t *testing.T, p *testProject) {
			require.NoError(t, os.RemoveAll(release.HistoryPath(p.path())))
		}},
		{"corrupt history", "the history entry of revision 1 cannot be read: decode ", func(t *testing.T, p *testProject) {
			require.NoError(t, os.WriteFile(p.entryPath(1), []byte("{bad"), 0600))
		}},
		{"wrong project name", `revision 1 belongs to project "demo", not "other"`, func(_ *testing.T, p *testProject) {
			p.global.ProjectName = "other"
		}},
		{"moved directory", "old absolute path", func(t *testing.T, p *testProject) {
			moved := filepath.Join(filepath.Dir(p.global.ProjectDir), "after")
			require.NoError(t, os.Rename(p.global.ProjectDir, moved))
			p.global.ProjectDir = moved
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart := teaTestChart(t)
			p := newTestProject(t)
			p.global.ProjectDir = filepath.Join(p.global.ProjectDir, "before")
			p.installed(chart, "v1")
			tc.change(t, p)

			// Resolving the chart would fail with another error.
			hidden := chart + "-hidden"
			require.NoError(t, os.Rename(chart, hidden))
			err := p.requireUnchanged(newUpgradeCmd, "--set", "message=v2", "--rollback-on-failure")
			require.ErrorContains(t, err, "cannot upgrade with --rollback-on-failure: ")
			require.ErrorContains(t, err, tc.want)
			require.ErrorContains(t, err, "\nleave out --rollback-on-failure to upgrade as usual")

			require.NoError(t, os.Rename(hidden, chart))
			p.upgrade("v2")
			p.requireMessage("v2")
		})
	}
}

func TestUpgradeRollbackOnFailureFlags(t *testing.T) {
	zero := time.Duration(0)
	for _, tc := range []struct {
		name              string
		args              []string
		upgrade, rollback api.CreateOptions
		start             api.StartOptions
		pull              string
		scale             int
	}{
		{
			name: "carried and dropped",
			args: []string{
				"--wait", "--wait-timeout=30", "--timeout=0", "--quiet-pull", "--remove-orphans=false", "--force-recreate",
				"--always-recreate-deps", "--renew-anon-volumes", "--pull=always", "--scale=cache=2", "--scale=worker=3",
			},
			upgrade:  api.CreateOptions{Recreate: api.RecreateForce, RecreateDependencies: api.RecreateForce, Timeout: &zero, QuietPull: true},
			rollback: api.CreateOptions{Recreate: api.RecreateForce, RecreateDependencies: api.RecreateForce, Timeout: &zero, QuietPull: true, Inherit: true},
			start:    api.StartOptions{Wait: true, WaitTimeout: 30 * time.Second},
			pull:     "always",
			scale:    3,
		},
		{
			name:     "no recreate",
			args:     []string{"--no-recreate"},
			upgrade:  api.CreateOptions{RemoveOrphans: true, Recreate: api.RecreateNever, RecreateDependencies: api.RecreateNever, Inherit: true},
			rollback: api.CreateOptions{RemoveOrphans: true, Recreate: api.RecreateDiverged, RecreateDependencies: api.RecreateDiverged, Inherit: true},
			pull:     "never",
			scale:    1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart := teaTestChart(t)
			addChartFile(t, chart, "templates/policy.yaml", "services:\n  worker: {pull_policy: never}\n")
			p := newTestProject(t).installed(chart, "v1")
			addChartFile(t, chart, "templates/cache.yaml", "services:\n  cache: {image: busybox}\n")

			var ups []compose.UpOptions
			p.client.up = func() error {
				ups = append(ups, p.client.options)
				worker := p.client.project.Services["worker"]
				if len(ups) == 1 {
					assert.Contains(t, p.client.project.Services, "cache")
					assert.Equal(t, tc.pull, worker.PullPolicy)
					assert.Equal(t, tc.scale, worker.GetScale())
					return errUp
				}
				assert.NotContains(t, p.client.project.Services, "cache")
				assert.Equal(t, "never", worker.PullPolicy)
				assert.Equal(t, 1, worker.GetScale())
				return nil
			}
			_, _, err := p.run(newUpgradeCmd, append(tc.args, "--set=message=v2", "--rollback-on-failure")...)
			require.ErrorIs(t, err, errUp)
			require.ErrorContains(t, err, "rolled back to revision 1")
			require.Len(t, ups, 2)
			assert.Equal(t, tc.upgrade, ups[0].Create)
			assert.Equal(t, tc.rollback, ups[1].Create)
			for _, up := range ups {
				assert.Equal(t, tc.start, up.Start)
				assert.False(t, up.NoStart)
			}
			p.requireMessage("v1")
		})
	}
}

func TestRollbackHelp(t *testing.T) {
	out, err := executeRoot(t, "rollback", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Data in volumes is not restored.")
	assert.Regexp(t, `--remove-orphans[^\n]*\(default true\)`, out)
	for _, flag := range []string{"--set", "--values", "--reset-values", "--version", "--commit", "--username", "--password", "--private-key"} {
		assert.NotContains(t, out, flag)
	}
	var flags []string
	NewRollbackCmd(t.Context(), &options.GlobalOptions{}).Flags().VisitAll(func(f *pflag.Flag) {
		flags = append(flags, f.Name)
		assert.Contains(t, out, "--"+f.Name)
	})
	assert.ElementsMatch(t, []string{
		"pull", "quiet-pull", "scale", "wait", "wait-timeout", "timeout", "remove-orphans", "force-recreate",
		"no-recreate", "always-recreate-deps", "renew-anon-volumes", "no-start",
	}, flags)
}

func TestHistoryIsProtected(t *testing.T) {
	t.Run("prune", func(t *testing.T) {
		p := newTestProject(t)
		p.client.services = []string{"web"}
		p.installed(helmTestChart(t), "v1")
		stale := p.path("stale")
		for _, command := range []commandConstructor{newUpgradeCmd, newRollbackCmd} {
			require.NoError(t, os.WriteFile(stale, nil, 0600))
			p.mustRun(command)
			assert.NoFileExists(t, stale)
		}
		assert.Len(t, p.states(), 3)
		assert.Equal(t, 3, p.record().Revision)
	})

	t.Run("convert", func(t *testing.T) {
		p := newTestProject(t).installed(teaTestChart(t), "v1")
		input := filepath.Join(t.TempDir(), "compose.yaml")
		require.NoError(t, os.WriteFile(input, []byte("name: demo\nservices: {web: {image: nginx}}\n"), 0600))
		entry, err := os.ReadFile(p.entryPath(1))
		require.NoError(t, err)
		record, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		for source, output := range map[string]string{helmChartDir: "compose.yaml", input: "Chart.yaml"} {
			stale := p.path("stale")
			require.NoError(t, os.WriteFile(stale, nil, 0600))
			_, _, err := runTeachart(t, "convert", source, "-p", "demo", "-o", p.path(), "--force")
			require.NoError(t, err)
			assert.FileExists(t, p.path(output))
			assert.NoFileExists(t, stale)
			got, err := os.ReadFile(p.entryPath(1))
			require.NoError(t, err)
			assert.Equal(t, entry, got)
			got, err = os.ReadFile(release.Path(p.path()))
			require.NoError(t, err)
			assert.Equal(t, record, got)
		}
	})

	t.Run("template", func(t *testing.T) {
		for _, name := range []string{"teachart-history", "teachart-history/1.json", "TeaChart-History/x/y.yaml"} {
			chart := writePackageChart(t, map[string]string{
				"Chart.yaml":             "name: demo\nversion: 0.1.0\n",
				"templates/compose.yaml": "services: {web: {image: busybox}}\n",
				"templates/" + name:      "content",
			})
			p := newTestProject(t)
			require.ErrorContains(t, p.requireUnchanged(newInstallCmd, "--dir", chart), "conflicts with the release history")
			assert.NoDirExists(t, p.path())
		}
	})
}

func TestHistoryUnreadableEntry(t *testing.T) {
	chart := teaTestChart(t)
	for name, content := range map[string]string{"corrupt": "{bad", "newer format": `{"schemaVersion":2}`} {
		t.Run(name, func(t *testing.T) {
			p := newTestProject(t).installed(chart, "v1")
			p.upgrade("v2")
			p.upgrade("v3")
			require.NoError(t, os.WriteFile(p.entryPath(1), []byte(content), 0600))

			out, err := p.root("history")
			require.NoError(t, err)
			assert.Contains(t, out, "WARNING: cannot read revision 1: ")
			assert.Regexp(t, `(?m)^3 .* deployed `, out)
			assert.Regexp(t, `(?m)^2 .* superseded `, out)
			assert.NotRegexp(t, `(?m)^1 `, out)
			assert.ErrorContains(t, p.requireUnchanged(newRollbackCmd, "1"), "teachart history")

			p.mustRun(newRollbackCmd)
			p.requireMessage("v2")
			assert.Equal(t, 4, p.record().Revision)
			got, err := os.ReadFile(p.entryPath(1))
			require.NoError(t, err)
			assert.Equal(t, content, string(got))
		})
	}
	t.Run("current entry", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		p.upgrade("v2")
		p.upgrade("v3")
		require.NoError(t, os.WriteFile(p.entryPath(3), []byte("{bad"), 0600))

		p.client.upErr = errUp
		_, stderr, err := p.run(newUpgradeCmd, "--set", "message=v4")
		p.client.upErr = nil
		require.ErrorIs(t, err, errUp)
		assert.ErrorContains(t, err, errUp.Error()+"\ncannot select a revision to roll back to: decode "+p.entryPath(3))
		assert.ErrorContains(t, err, "`teachart history`")
		assert.ErrorContains(t, err, "`teachart rollback REVISION`")
		assert.NotContains(t, err.Error(), "there is no revision to roll back to")
		assert.Contains(t, stderr, "NOTICE: revision 3 has a history entry that cannot be read")
		assert.NotContains(t, stderr, "has no history")
		assert.Equal(t, release.StatusFailed, p.entry(4).Status)
		assert.Equal(t, 3, p.record().Revision)
		out, _ := p.root("status")
		assert.Contains(t, out, "Latest operation: revision 4 failed\n")

		assert.ErrorContains(t, p.requireUnchanged(newRollbackCmd), "teachart history")
		p.mustRun(newRollbackCmd, "2")
		p.requireMessage("v2")
		assert.Equal(t, 5, p.record().Revision)
	})
	t.Run("only entry", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		require.NoError(t, os.WriteFile(p.entryPath(1), []byte("{bad"), 0600))

		p.client.upErr = errUp
		_, stderr, err := p.run(newUpgradeCmd, "--set", "message=v2")
		p.client.upErr = nil
		require.ErrorIs(t, err, errUp)
		assert.ErrorContains(t, err, errUp.Error()+"\ncannot roll back: decode "+p.entryPath(1))
		assert.ErrorContains(t, err, "run `teachart upgrade` to redeploy the recorded revision 1")
		assert.NotContains(t, err.Error(), "teachart rollback")
		assert.NotContains(t, err.Error(), "there is no revision")
		assert.NotContains(t, stderr, "has no history")
		for _, args := range [][]string{nil, {"1"}, {"2"}} {
			_ = p.requireUnchanged(newRollbackCmd, args...)
		}

		p.mustRun(newUpgradeCmd)
		p.requireMessage("v1")
		assert.Equal(t, 3, p.record().Revision)
	})
	t.Run("status", func(t *testing.T) {
		p := newTestProject(t).installed(chart, "v1")
		require.NoError(t, os.RemoveAll(release.HistoryPath(p.path())))
		require.NoError(t, os.WriteFile(release.HistoryPath(p.path()), nil, 0600))
		out, _ := p.root("status")
		assert.Contains(t, out, releaseStatus(p.record()))
		assert.NotContains(t, out, "Latest operation")
	})
}

func TestRollbackProjectMismatch(t *testing.T) {
	for name, chart := range map[string]string{"teachart": teaTestChart(t), "helm": helmTestChart(t)} {
		t.Run(name, func(t *testing.T) {
			p := newTestProject(t)
			p.global.ProjectDir = filepath.Join(p.global.ProjectDir, "before")
			p.client.services = []string{"web"}
			p.installed(chart, "v1")
			want := p.generated()
			p.upgrade("v2")

			p.global.ProjectName = "other"
			assert.ErrorContains(t, p.requireUnchanged(newRollbackCmd), "pass -p demo")
			err := p.failUp(newUpgradeCmd, "--set", "message=v3")
			assert.ErrorContains(t, err, "\ncannot roll back: wrong project name: revision 2 belongs to project \"demo\", not \"other\", pass -p demo to roll back")
			assert.NotContains(t, err.Error(), "teachart upgrade")
			assert.NotContains(t, err.Error(), "teachart rollback")
			out, _ := p.root("status")
			assert.Contains(t, out, "Latest operation: revision 3 failed\n")
			p.global.ProjectName = "demo"
			const suggestion = "run `teachart rollback` to return to revision 2"
			out, _ = p.root("status")
			assert.Contains(t, out, "Latest operation: revision 3 failed, "+suggestion+"\n")

			moved := filepath.Join(filepath.Dir(p.global.ProjectDir), "after")
			require.NoError(t, os.Rename(p.global.ProjectDir, moved))
			if name == "teachart" {
				original := p.global.ProjectDir
				p.global.ProjectDir = moved
				assert.ErrorContains(t, p.requireUnchanged(newRollbackCmd), "old absolute path")
				err := p.failUp(newUpgradeCmd, "--set", "message=v4")
				assert.ErrorContains(t, err, "\ncannot roll back: revision 2 was deployed in ")
				assert.ErrorContains(t, err, "old absolute path, run `teachart upgrade` to redeploy the recorded revision 2")
				assert.NotContains(t, err.Error(), "teachart rollback")
				out, _ := p.root("status")
				assert.Contains(t, out, "Latest operation: revision 4 failed\n")
				if err := os.Symlink(moved, original); err != nil {
					t.Skip("this host cannot create symbolic links")
				}
				p.mustRun(newRollbackCmd, "1")
				p.requireMessage("v1")
				return
			}
			p.global.ProjectDir = moved
			err = p.failUp(newUpgradeCmd, "--set", "message=v4")
			assert.ErrorContains(t, err, suggestion)
			out, _ = p.root("status")
			assert.Contains(t, out, "Latest operation: revision 4 failed, "+suggestion+"\n")
			p.mustRun(newRollbackCmd, "1")
			assert.Equal(t, want, p.generated())
			assert.Equal(t, p.path(), p.entry(5).TempDir)
		})
	}

	t.Run("renamed directory without a project name", func(t *testing.T) {
		p := newTestProject(t)
		parent := p.global.ProjectDir
		p.global.ProjectName = ""
		p.global.ProjectDir = filepath.Join(parent, "first")
		p.installed(teaTestChart(t), "v1")
		p.upgrade("v2")
		renamed := filepath.Join(parent, "second")
		require.NoError(t, os.Rename(p.global.ProjectDir, renamed))
		p.global.ProjectDir = renamed

		err := p.requireUnchanged(newRollbackCmd)
		assert.ErrorContains(t, err, "old absolute path")
		assert.NotContains(t, err.Error(), "pass -p")
		err = p.failUp(newUpgradeCmd, "--set", "message=v3")
		assert.ErrorContains(t, err, "old absolute path, run `teachart -p first upgrade` to redeploy the recorded revision 2")
		assert.NotContains(t, err.Error(), "pass -p")
		assert.NotContains(t, err.Error(), "teachart rollback")

		require.NoError(t, os.RemoveAll(release.HistoryPath(p.path())))
		err = p.failUp(newUpgradeCmd, "--set", "message=v3")
		assert.ErrorContains(t, err, "there is no revision to roll back to, run `teachart -p first upgrade`")
	})

	t.Run("another revision qualifies", func(t *testing.T) {
		p := newTestProject(t)
		parent := p.global.ProjectDir
		first, second := filepath.Join(parent, "first"), filepath.Join(parent, "second")
		p.global.ProjectDir = first
		p.installed(teaTestChart(t), "v1")
		require.NoError(t, os.Rename(first, second))
		p.global.ProjectDir = second
		p.upgrade("v2")
		require.NoError(t, os.Rename(second, first))
		p.global.ProjectDir = first

		err := p.failUp(newUpgradeCmd, "--set", "message=v3")
		assert.ErrorContains(t, err, "\ncannot select a revision to roll back to: revision 2 was deployed in ")
		assert.ErrorContains(t, err, "`teachart rollback REVISION`")
		out, _ := p.root("status")
		assert.Contains(t, out, "Latest operation: revision 3 failed\n")
		p.mustRun(newRollbackCmd, "1")
		p.requireMessage("v1")
	})
}
