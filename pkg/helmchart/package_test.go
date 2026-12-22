// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/repo"
)

func readPackage(t *testing.T, path string) map[string]string {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	gz, err := gzip.NewReader(file)
	require.NoError(t, err)
	files := map[string]string{}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		require.NoError(t, err)
		require.Equal(t, byte(tar.TypeReg), header.Typeflag, header.Name)
		require.Equal(t, int64(0o644), header.Mode, header.Name)
		require.Positive(t, header.ModTime.Unix(), header.Name)
		require.NotContains(t, files, header.Name)
		content, err := io.ReadAll(reader)
		require.NoError(t, err)
		files[header.Name] = string(content)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestPackageLayout(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":                    "name: cache\nversion: 1.2.3-rc.1\n",
		"values.yaml":                   "image: redis\n",
		"templates/nested/compose.yaml": "services: {}\n",
	})
	destination := t.TempDir()
	path, err := Package(dir, destination)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(destination, "cache-1.2.3-rc.1.tgz"), path)
	require.Equal(t, map[string]string{
		"cache/Chart.yaml":                    "name: cache\nversion: 1.2.3-rc.1\n",
		"cache/values.yaml":                   "image: redis\n",
		"cache/templates/nested/compose.yaml": "services: {}\n",
	}, readPackage(t, path))
}

func TestPackagePreservesFiles(t *testing.T) {
	const dependencies = "dependencies:\n  - name: db\n    version: '>=1.0.0'\n    repository: https://charts.example.org\n"
	files := map[string]string{
		"Chart.yaml":             "# keep this comment\nname: demo\nversion: 0.1.0\ncomposeVersion: \">=2.20\"\n" + dependencies,
		"Chart.lock":             dependencies + "digest: sha256:abc\ngenerated: \"2024-01-01T00:00:00Z\"\n",
		"values.yaml":            "# default\r\nimage:   redis\r\n",
		"templates/compose.yaml": "services:\n  web:\n    image: {{ .Values.image }}\n",
		"files/data.bin":         "\x00\xff\x01binary",
		"empty.txt":              "",
	}
	path, err := Package(newChartDir(t, files), t.TempDir())
	require.NoError(t, err)

	want := map[string]string{}
	for name, content := range files {
		want["demo/"+name] = content
	}
	got := readPackage(t, path)
	require.Equal(t, want, got)
	require.NotContains(t, got["demo/Chart.yaml"], "apiVersion")
}

func TestPackageHelmIgnore(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		".helmignore":            "*.log\nignored/\n",
		"Chart.yaml":             "name: demo\nversion: 0.1.0\n",
		"debug.log":              "ignored",
		"files/debug.log":        "ignored",
		"ignored/file.txt":       "ignored",
		"files/kept.txt":         "kept",
		"templates/compose.yaml": "services: {}\n",
	})
	path, err := Package(dir, t.TempDir())
	require.NoError(t, err)
	names := []string{}
	for name := range readPackage(t, path) {
		names = append(names, name)
	}
	require.ElementsMatch(t, []string{
		"demo/.helmignore",
		"demo/Chart.yaml",
		"demo/files/kept.txt",
		"demo/templates/compose.yaml",
	}, names)
}

func TestPackageVendoredCharts(t *testing.T) {
	const unpacked = "# vendored\nname: unpacked\nversion: 1.0.0\n"
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":                 "name: demo\nversion: 0.1.0\ndependencies:\n  - name: unpacked\n    repository: file://../unpacked\n  - name: packed\n    repository: file://../packed\n",
		"charts/unpacked/Chart.yaml": unpacked,
	})
	vendored := filepath.Join(dir, "charts", "packed-2.0.0.tgz")
	writeArchive(t, vendored, map[string]string{"packed/Chart.yaml": "name: packed\nversion: 2.0.0\n"})
	vendoredBytes, err := os.ReadFile(vendored)
	require.NoError(t, err)

	path, err := Package(dir, t.TempDir())
	require.NoError(t, err)
	files := readPackage(t, path)
	require.Len(t, files, 3)
	require.Equal(t, unpacked, files["demo/charts/unpacked/Chart.yaml"])
	require.Equal(t, string(vendoredBytes), files["demo/charts/packed-2.0.0.tgz"])

	ch, err := (Dependencies{}).LoadTeaChart(path)
	require.NoError(t, err)
	versions := map[string]string{}
	for _, sub := range ch.Dependencies() {
		versions[sub.Name()] = sub.Metadata.Version
	}
	require.Equal(t, map[string]string{"unpacked": "1.0.0", "packed": "2.0.0"}, versions)
}

func TestPackageMissingDependencies(t *testing.T) {
	const parent = "name: demo\nversion: 0.1.0\n"
	dependency := func(repository string) string {
		return "dependencies:\n  - name: cache\n    version: 1.0.0\n    repository: " + repository + "\n"
	}
	middle := "name: middle\nversion: 1.0.0\n" + dependency("file://../cache")

	for _, tc := range []struct {
		name    string
		files   map[string]string
		archive map[string]string
		want    string
	}{
		{name: "local", files: map[string]string{"Chart.yaml": parent + dependency("file://../cache")}, want: "charts/"},
		{name: "disabled local", files: map[string]string{
			"Chart.yaml":  parent + dependency("file://../cache") + "    condition: cache.enabled\n",
			"values.yaml": "cache:\n  enabled: false\n",
		}, want: "charts/"},
		{name: "local of a vendored directory", files: map[string]string{
			"Chart.yaml":               parent,
			"charts/middle/Chart.yaml": middle,
		}, want: `of chart "middle"`},
		{name: "local of a vendored archive", files: map[string]string{"Chart.yaml": parent},
			archive: map[string]string{"middle/Chart.yaml": middle}, want: `of chart "middle"`},
		{name: "no repository", files: map[string]string{"Chart.yaml": parent + dependency(`""`)}, want: "no repository is declared"},
		{name: "unsupported scheme", files: map[string]string{"Chart.yaml": parent + dependency("ftp://example.org")}, want: "is not supported"},
		{name: "repository alias", files: map[string]string{"Chart.yaml": parent + dependency(`"@stable"`)}, want: "is not supported"},
		{name: "invalid URL", files: map[string]string{"Chart.yaml": parent + dependency("https://%zz")}, want: "invalid dependency URL"},
		{name: "https credentials", files: map[string]string{"Chart.yaml": parent + dependency("https://user:hidden@example.org")}, want: "invalid dependency URL"},
		{name: "oci credentials", files: map[string]string{"Chart.yaml": parent + dependency("oci://user:hidden@example.org/charts")}, want: "invalid dependency URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newChartDir(t, tc.files)
			if tc.archive != nil {
				require.NoError(t, os.Mkdir(filepath.Join(dir, "charts"), 0o755))
				writeArchive(t, filepath.Join(dir, "charts", "middle.tgz"), tc.archive)
			}
			destination := filepath.Join(t.TempDir(), "out")
			_, err := Package(dir, destination)
			require.ErrorContains(t, err, `cannot package dependency "cache"`)
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "hidden")
			require.NoDirExists(t, destination)
		})
	}

	// Connections are counted because an untrusted certificate stops clients before they send a request.
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.StartTLS()
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "https://")
	for _, repository := range []string{
		"https://" + host,
		"http://" + host,
		"oci://" + host + "/charts",
		"git+https://" + host + "/cache.git",
		"git+ssh://git@" + host + "/cache.git",
		"git+file:///missing/cache.git",
	} {
		scheme, _, _ := strings.Cut(repository, "://")
		t.Run("fetchable "+scheme, func(t *testing.T) {
			dir := newChartDir(t, map[string]string{"Chart.yaml": parent + dependency(repository)})
			path, err := Package(dir, t.TempDir())
			require.NoError(t, err)
			require.Equal(t, map[string]string{"demo/Chart.yaml": parent + dependency(repository)}, readPackage(t, path))
			require.Zero(t, connections.Load())
		})
	}
}

func TestPackageDestination(t *testing.T) {
	const metadata = "name: demo\nversion: 0.1.0\n"
	const archive = "demo-0.1.0.tgz"
	dir := newChartDir(t, map[string]string{"Chart.yaml": metadata, "values.yaml": "v: 1\n"})
	destination := filepath.Join(t.TempDir(), "new", "nested")
	target := filepath.Join(destination, archive)

	path, err := Package(dir, destination)
	require.NoError(t, err)
	require.Equal(t, target, path)
	require.Equal(t, "v: 1\n", readPackage(t, path)["demo/values.yaml"])
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}

	writeFiles(t, dir, map[string]string{"values.yaml": "v: 2\n"})
	_, err = Package(dir, destination)
	require.NoError(t, err)
	require.Equal(t, "v: 2\n", readPackage(t, path)["demo/values.yaml"])
	require.Equal(t, []string{archive}, dirNames(t, destination))

	before, err := os.ReadFile(target)
	require.NoError(t, err)
	requireUntouched := func(t *testing.T) {
		t.Helper()
		after, err := os.ReadFile(target)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Equal(t, []string{archive}, dirNames(t, destination))
	}

	t.Run("validation failure", func(t *testing.T) {
		broken := newChartDir(t, map[string]string{
			"Chart.yaml": metadata + "dependencies:\n  - name: cache\n    repository: file://../cache\n",
		})
		_, err := Package(broken, destination)
		require.Error(t, err)
		requireUntouched(t)
	})
	t.Run("write failure", func(t *testing.T) {
		ch, err := loader.LoadDir(dir)
		require.NoError(t, err)
		ch.Raw = append(ch.Raw, &chart.File{Name: "tar rejects NUL\x00"})
		require.Error(t, writePackage(target, ch))
		requireUntouched(t)
	})
	t.Run("rename failure", func(t *testing.T) {
		blocked := t.TempDir()
		writeFiles(t, blocked, map[string]string{archive + "/file": "keep"})
		_, err := Package(dir, blocked)
		require.Error(t, err)
		require.Equal(t, []string{archive}, dirNames(t, blocked))
		require.FileExists(t, filepath.Join(blocked, archive, "file"))
	})
}

func TestPackageRejectsUnloadableArchive(t *testing.T) {
	const archive = "Chart.yaml-0.1.0.tgz"
	dir := newChartDir(t, map[string]string{"Chart.yaml": "name: Chart.yaml\nversion: 0.1.0\n"})
	destination := t.TempDir()
	_, err := Package(dir, destination)
	require.ErrorContains(t, err, "packaged chart cannot be loaded: chart yaml not in base directory")
	require.Empty(t, dirNames(t, destination))

	writeFiles(t, destination, map[string]string{archive: "existing package"})
	_, err = Package(dir, destination)
	require.ErrorContains(t, err, "packaged chart cannot be loaded")
	content, err := os.ReadFile(filepath.Join(destination, archive))
	require.NoError(t, err)
	require.Equal(t, "existing package", string(content))
	require.Equal(t, []string{archive}, dirNames(t, destination))
}

func TestPackageRejectsParentPrefixInFileName(t *testing.T) {
	const metadata = "name: demo\nversion: 0.1.0\n"
	for _, name := range []string{"..data", "..dir/file.txt"} {
		t.Run(name, func(t *testing.T) {
			destination := filepath.Join(t.TempDir(), "out")
			_, err := Package(newChartDir(t, map[string]string{"Chart.yaml": metadata, name: "x"}), destination)
			require.EqualError(t, err, `file name "`+name+`" in chart "demo" is invalid`)
			require.NoDirExists(t, destination)
		})
	}

	path, err := Package(newChartDir(t, map[string]string{"Chart.yaml": metadata, "files/..data": "x"}), t.TempDir())
	require.NoError(t, err)
	require.Contains(t, readPackage(t, path), "demo/files/..data")
}

func TestPackageRejectsBackslashInFileName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslash is a path separator on Windows")
	}
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":    "name: demo\nversion: 0.1.0\n",
		`files/a\b.txt`: "x",
	})
	destination := filepath.Join(t.TempDir(), "out")
	_, err := Package(dir, destination)
	require.ErrorContains(t, err, `file name "files/a\\b.txt" in chart "demo" is invalid`)
	require.NoDirExists(t, destination)
}

func TestPackageDependencyDepth(t *testing.T) {
	nested := func(levels int) string {
		files := map[string]string{"Chart.yaml": "name: demo\nversion: 0.1.0\n"}
		for level := 1; level <= levels; level++ {
			files[strings.Repeat("charts/sub/", level)+"Chart.yaml"] = "name: sub\nversion: 1.0.0\n"
		}
		return newChartDir(t, files)
	}

	parent := newChartDir(t, map[string]string{"Chart.yaml": "name: parent\nversion: 1.0.0\n"})
	_, err := Package(nested(9), filepath.Join(parent, "charts"))
	require.NoError(t, err)
	ch, err := (Dependencies{}).LoadTeaChart(parent)
	require.NoError(t, err)
	levels := 0
	for len(ch.Dependencies()) > 0 {
		ch = ch.Dependencies()[0]
		levels++
	}
	require.Equal(t, 10, levels)

	destination := filepath.Join(t.TempDir(), "out")
	_, err = Package(nested(10), destination)
	require.EqualError(t, err, "charts/ can contain at most 9 levels of nested charts, so the package can be used as a dependency")
	require.NoDirExists(t, destination)
}

func TestPackageRepositoryDependency(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("HELM_REPOSITORY_CACHE", cache)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(cache, "repositories.yaml"))

	const compose = "services:\n  web:\n    image: redis\n"
	repository := t.TempDir()
	_, err := Package(newChartDir(t, map[string]string{
		"Chart.yaml":             "name: child\nversion: 1.0.0\n",
		"templates/compose.yaml": compose,
	}), repository)
	require.NoError(t, err)

	index, err := repo.IndexDirectory(repository, "")
	require.NoError(t, err)
	require.True(t, index.Has("child", "1.0.0"))
	require.NoError(t, index.WriteFile(filepath.Join(repository, "index.yaml"), 0o644))
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	defer server.Close()

	parent := newChartDir(t, map[string]string{
		"Chart.yaml": "name: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: '>=0.1.0'\n    repository: " + server.URL + "\n",
	})
	ch, err := (Dependencies{}).LoadTeaChart(parent)
	require.NoError(t, err)
	require.Len(t, ch.Dependencies(), 1)
	child := ch.Dependencies()[0]
	require.Equal(t, "child", child.Name())
	require.Equal(t, "1.0.0", child.Metadata.Version)
	require.Len(t, child.Templates, 1)
	require.Equal(t, compose, string(child.Templates[0].Data))
}
