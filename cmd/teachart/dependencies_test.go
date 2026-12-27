// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

const subMetadata = "name: sub\nversion: 0.1.0\n"

func writeDependency(t *testing.T, parent, repository, tag string) {
	t.Helper()
	data := fmt.Sprintf("name: parent\nversion: 1.0.0\ndependencies:\n  - name: sub\n    repository: %q\n    version: %q\n", repository, tag)
	require.NoError(t, os.WriteFile(filepath.Join(parent, "Chart.yaml"), []byte(data), 0644))
}

func (f *repoFixture) addVersion(tag, chart string) {
	f.t.Helper()
	require.NoError(f.t, os.MkdirAll(filepath.Join(f.dir, "templates"), 0755))
	data := fmt.Sprintf("services:\n  sub-%s:\n    image: busybox\n", tag)
	require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, "templates/sub.yaml"), []byte(data), 0644))
	f.git("add", "templates")
	f.commit(chart)
	f.git("tag", tag)
}

func (f *repoFixture) addLeaf() {
	f.t.Helper()
	require.NoError(f.t, os.MkdirAll(filepath.Join(f.dir, "leaf/templates"), 0755))
	require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, "leaf/Chart.yaml"), []byte("name: leaf\nversion: 1.0.0\n"), 0644))
	require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, "leaf/templates/leaf.yaml"), []byte("services:\n  leaf-svc:\n    image: nginx\n"), 0644))
	f.git("add", "leaf")
}

func TestGitDependency(t *testing.T) {
	f := newRepoFixture(t, "main")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	f.addVersion("v1", subMetadata)
	f.addVersion("v2", subMetadata)
	render := func(tag string) (string, error) {
		writeDependency(t, parent, "git+"+f.url, tag)
		out, _, err := runTeachart(t, "template", "--dir", parent, "--save")
		return out, err
	}
	out, err := render("v1")
	require.NoError(t, err)
	require.Contains(t, out, "sub-v1:")
	require.NotContains(t, out, "sub-v2:")
	require.NoDirExists(t, filepath.Join(parent, "charts"))
	aliases := fmt.Sprintf(`name: parent
version: 1.0.0
dependencies:
  - name: sub
    alias: first
    repository: git+%s
    version: v1
  - name: sub
    alias: second
    repository: git+%s
    version: v2
`, f.url, f.url)
	require.NoError(t, os.WriteFile(filepath.Join(parent, "Chart.yaml"), []byte(aliases), 0644))
	_, _, err = runTeachart(t, "template", "--dir", parent, "--save")
	require.NoError(t, err)
	for alias, tag := range map[string]string{"first": "v1", "second": "v2"} {
		data, err := os.ReadFile(filepath.Join(".teachart/charts", alias, "sub.yaml"))
		require.NoError(t, err)
		require.Contains(t, string(data), "sub-"+tag+":")
	}
	f.addVersion("v3.0.0-rc.1", subMetadata)
	f.addLeaf()
	f.addVersion("release", subMetadata+"dependencies:\n  - name: leaf\n    repository: file://leaf\n")
	for _, tag := range []string{"", "latest"} {
		out, err = render(tag)
		require.NoError(t, err)
		require.Contains(t, out, "sub-v2:")
	}
	out, err = render("v3.0.0-rc.1")
	require.NoError(t, err)
	require.Contains(t, out, "sub-v3.0.0-rc.1:")
	out, err = render("release")
	require.NoError(t, err)
	require.Contains(t, out, "sub-release:")
	require.Contains(t, out, "leaf-svc:")
	require.FileExists(t, ".teachart/charts/sub/charts/leaf/leaf.yaml")
	out, _, err = runTeachart(t, "lint", parent)
	require.NoError(t, err, out)
	require.Contains(t, out, "sub-release:")
	f.addVersion("v4", "apiVersion: v1\n"+subMetadata)
	_, err = render("v4")
	require.ErrorContains(t, err, "teachart charts can only depend on teachart charts")
	for _, tag := range []string{"v1", "v2", "v3.0.0-rc.1", "release", "v4"} {
		f.git("tag", "-d", tag)
	}
	for _, tag := range []string{"v9", "v1", "main"} {
		out, err = render(tag)
		require.ErrorContains(t, err, `cannot resolve dependency "sub" of chart "parent"`)
		require.ErrorContains(t, err, tag)
		require.NotContains(t, out, "sub-v4:")
	}
}

func TestGitDependencyParallel(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.addVersion("v1", subMetadata)
	f.addVersion("v2", subMetadata)
	parents := map[string]string{}
	for _, tag := range []string{"v1", "v2"} {
		parents[tag] = newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
		writeDependency(t, parents[tag], "git+"+f.url, tag)
	}
	cache, err := f.global.DependencyCacheDir()
	require.NoError(t, err)
	require.NoDirExists(t, cache)
	exe, err := os.Executable()
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()

	type process struct {
		tag, other     string
		cmd            *exec.Cmd
		stdout, stderr bytes.Buffer
		err            error
	}
	for round := range 15 {
		processes := []*process{{tag: "v1", other: "v2"}, {tag: "v2", other: "v1"}, {tag: "v1", other: "v2"}, {tag: "v2", other: "v1"}}
		for _, p := range processes {
			p.cmd = exec.CommandContext(ctx, exe, "template", "--dir", parents[p.tag])
			p.cmd.Env = append(os.Environ(), commandProcessEnv+"=1")
			p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
			// A killed process can leave a git child that keeps the output pipes open.
			p.cmd.WaitDelay = 5 * time.Second
			p.err = p.cmd.Start()
		}
		for _, p := range processes {
			if p.err == nil {
				p.err = p.cmd.Wait()
			}
		}
		for i, p := range processes {
			out, stderr := p.stdout.String(), p.stderr.String()
			require.NoError(t, p.err, "round %d, process %d, %s: %s", round, i, p.tag, stderr)
			require.Contains(t, out, "sub-"+p.tag+":", "round %d, process %d: %s", round, i, stderr)
			require.NotContains(t, out, "sub-"+p.other+":", "round %d, process %d: %s", round, i, stderr)
		}
	}
}

func TestGitDependencyNestedSameRepo(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.addVersion("v1", subMetadata)
	f.addLeaf()
	f.addVersion("v2", subMetadata+fmt.Sprintf(`dependencies:
  - name: sub
    alias: previous
    repository: git+%s
    version: v1
  - name: leaf
    repository: file://leaf
`, f.url))
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	writeDependency(t, parent, "git+"+f.url, "v2")
	t.Chdir(t.TempDir())
	out, _, err := runTeachart(t, "template", "--dir", parent)
	require.NoError(t, err)
	for _, service := range []string{"sub-v2:", "sub-v1:", "leaf-svc:"} {
		require.Contains(t, out, service)
	}
}

func TestGitDependencyCleanup(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.addVersion("v1", subMetadata)
	f.addVersion("v2", subMetadata+"dependencies:\n  - name: leaf\n    repository: file://leaf\n")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	temp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}
	require.Equal(t, temp, os.TempDir())
	requireNoCopy := func() {
		t.Helper()
		entries, err := os.ReadDir(temp)
		require.NoError(t, err)
		require.Empty(t, entries)
	}

	writeDependency(t, parent, "git+"+f.url, "v1")
	out, _, err := runTeachart(t, "template", "--dir", parent)
	require.NoError(t, err)
	require.Contains(t, out, "sub-v1:")
	requireNoCopy()

	writeDependency(t, parent, "git+"+f.url, "v2")
	_, _, err = runTeachart(t, "template", "--dir", parent)
	require.ErrorContains(t, err, `cannot resolve dependency "leaf" of chart "sub"`)
	requireNoCopy()
}

func TestGitDependencyDefaultBranch(t *testing.T) {
	f := newRepoFixture(t, "master")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	addCommit := func(service string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "templates"), 0755))
		data := fmt.Sprintf("services:\n  %s:\n    image: busybox\n", service)
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates/sub.yaml"), []byte(data), 0644))
		f.git("add", "templates")
		f.commit("name: sub\nversion: 0.1.0\n")
	}
	render := func(version string) (string, error) {
		writeDependency(t, parent, "git+"+f.url, version)
		out, _, err := runTeachart(t, "template", "--dir", parent)
		return out, err
	}
	requireLatest := func(service string) {
		t.Helper()
		for _, version := range []string{"", "latest"} {
			out, err := render(version)
			require.NoError(t, err)
			require.Contains(t, out, service+":")
		}
	}
	_, err := render("")
	require.ErrorIs(t, err, repo.ErrNoVersion)
	addCommit("first")
	requireLatest("first")
	addCommit("second")
	requireLatest("second")
	for _, version := range []string{"v9", "master"} {
		_, err := render(version)
		require.ErrorContains(t, err, `fetch tag "`+version+`": tag not found`)
	}
	f.git("tag", "v1")
	addCommit("third")
	requireLatest("second")
	f.git("tag", "-d", "v1")
	requireLatest("third")
	f.git("branch", "-m", "master", "release")
	addCommit("fourth")
	requireLatest("fourth")
	f.git("branch", "-m", "release", "moving")
	f.git("branch", "-m", "moving", "release/1.0")
	addCommit("fifth")
	requireLatest("fifth")
	f.git("symbolic-ref", "HEAD", "refs/heads/absent")
	_, err = render("latest")
	require.ErrorIs(t, err, repo.ErrNoVersion)
	require.ErrorContains(t, err, `"latest"`)
}

func TestDependencyFailure(t *testing.T) {
	parent := newLintChart(t, "compose.yaml", "invalid")
	good := newLintChart(t, "compose.yaml", "services:\n  web:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	writeDependency(t, parent, "ftp://example.org/sub", "")
	out, _, err := runTeachart(t, "lint", parent, good)
	require.Error(t, err)
	require.Contains(t, out, "git+")
	require.Contains(t, out, "2 chart(s) linted, 1 chart(s) failed")
	writeDependency(t, parent, "", "")
	_, _, err = runTeachart(t, "template", "--dir", parent, "--save")
	require.ErrorContains(t, err, "not found in charts/ and no repository is declared")
	writeDependency(t, parent, "git+https://127.0.0.1:9/none.git", "missing")
	out, stderr, err := runTeachart(t, "install", "--dir", parent, "--debug", "--username", "dummy", "--password", "test-secret")
	require.ErrorContains(t, err, `cannot resolve dependency "sub" of chart "parent"`)
	require.NotContains(t, out+stderr+err.Error(), "test-secret")
	require.NoDirExists(t, ".teachart")
}

func TestPrepareTeaChartDependencies(t *testing.T) {
	g := &options.GlobalOptions{ProjectDir: t.TempDir(), TempDirName: "rendered"}
	opts := newInstallOptions(g)
	opts.Dir = "../../tests/data/dependencies/parent"
	opts.helm.chartType = "auto"
	chart, err := resolveChart(t.Context(), g, opts.ChartOptions, opts.helm, nil, "", "")
	require.NoError(t, err)
	project, err := prepareTeaChart(chart, opts)
	require.NoError(t, err)
	require.Equal(t, "Root notes", strings.TrimSpace(project.notes))
	require.Len(t, project.composeFiles, 3)
	require.Contains(t, project.composeFiles, "charts/primary/services/sub.yaml")
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	record := roundTripInstallRelease(t, opts, location, chart)
	upgrade := upgradeOptionsForTest(t, record, "--set", "primary.enabled=false")
	upgrade.GlobalOptions = g
	updated, err := resolveChart(t.Context(), g, upgrade.ChartOptions, upgrade.helm, nil, "", "")
	require.NoError(t, err)
	updated.values, err = upgrade.userValues(updated.chartType, record)
	require.NoError(t, err)
	project, err = prepareTeaChart(updated, upgrade)
	require.NoError(t, err)
	require.Equal(t, "Root notes", strings.TrimSpace(project.notes))
	require.ElementsMatch(t, []string{"compose.yaml", "charts/secondary/services/sub.yaml"}, project.composeFiles)
}
