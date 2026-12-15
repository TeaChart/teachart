// Copyright © 2026 TeaChart Authors

package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/options"
)

func writeDependency(t *testing.T, parent, repository, tag string) {
	t.Helper()
	data := fmt.Sprintf("name: parent\nversion: 1.0.0\ndependencies:\n  - name: sub\n    repository: %q\n    version: %q\n", repository, tag)
	require.NoError(t, os.WriteFile(filepath.Join(parent, "Chart.yaml"), []byte(data), 0644))
}

func TestGitDependency(t *testing.T) {
	f := newRepoFixture(t, "main")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	const metadata = "name: sub\nversion: 0.1.0\n"
	addVersion := func(tag, chart string) {
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "templates"), 0755))
		data := fmt.Sprintf("services:\n  sub-%s:\n    image: busybox\n", tag)
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates/sub.yaml"), []byte(data), 0644))
		f.git("add", "templates")
		f.commit(chart)
		f.git("tag", tag)
	}
	addVersion("v1", metadata)
	addVersion("v2", metadata)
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
	for _, tag := range []string{"", "latest"} {
		out, err = render(tag)
		require.NoError(t, err)
		require.Contains(t, out, "sub-v2:")
	}
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "leaf/templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "leaf/Chart.yaml"), []byte("name: leaf\nversion: 1.0.0\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "leaf/templates/leaf.yaml"), []byte("services:\n  leaf-svc:\n    image: nginx\n"), 0644))
	f.git("add", "leaf")
	addVersion("release", metadata+"dependencies:\n  - name: leaf\n    repository: file://leaf\n")
	out, err = render("latest")
	require.NoError(t, err)
	require.Contains(t, out, "leaf-svc:")
	require.FileExists(t, ".teachart/charts/sub/charts/leaf/leaf.yaml")
	out, _, err = runTeachart(t, "lint", parent)
	require.NoError(t, err, out)
	require.Contains(t, out, "sub-release:")
	addVersion("v4", "apiVersion: v1\n"+metadata)
	_, err = render("v4")
	require.ErrorContains(t, err, "teachart charts can only depend on teachart charts")
	for _, tag := range []string{"v1", "v2", "release", "v4"} {
		f.git("tag", "-d", tag)
	}
	for _, tag := range []string{"v9", "v1", "latest"} {
		out, err = render(tag)
		require.ErrorContains(t, err, `cannot resolve dependency "sub" of chart "parent"`)
		require.ErrorContains(t, err, tag)
		require.NotContains(t, out, "sub-v4:")
	}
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
	project := g.GetProjectOptions()
	notes, err := prepareTeaChart(chart, opts, project)
	require.NoError(t, err)
	require.Equal(t, "Root notes", strings.TrimSpace(notes))
	require.Len(t, project.ConfigPaths, 3)
	require.Contains(t, project.ConfigPaths, filepath.Join(g.GetTempDir(), "charts/primary/services/sub.yaml"))
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	record := roundTripInstallRelease(t, opts, location, chart)
	upgrade := upgradeOptionsForTest(t, record, "--set", "primary.enabled=false")
	upgrade.GlobalOptions = g
	updated, err := resolveChart(t.Context(), g, upgrade.ChartOptions, upgrade.helm, nil, "", "")
	require.NoError(t, err)
	updated.values, err = upgrade.userValues(updated.chartType, record)
	require.NoError(t, err)
	notes, err = prepareTeaChart(updated, upgrade, project)
	require.NoError(t, err)
	require.Equal(t, "Root notes", strings.TrimSpace(notes))
	require.ElementsMatch(t, []string{
		filepath.Join(g.GetTempDir(), "compose.yaml"),
		filepath.Join(g.GetTempDir(), "charts/secondary/services/sub.yaml"),
	}, project.ConfigPaths)
}
