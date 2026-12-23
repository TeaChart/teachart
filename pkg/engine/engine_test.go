package engine

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/engine/helm"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/values"
	"helm.sh/helm/v3/pkg/chart/loader"
	helm_values "helm.sh/helm/v3/pkg/cli/values"
)

const testChartDir = "../../tests/data/chart"
const parentDir = "../../tests/data/dependencies/parent"
const testValuesFile = "../../tests/data/values.yaml"

var testTeaChart = values.TeaChart{
	ProjectName: "test",
	ProjectDir:  "",
	TempDir:     app.DefaultTemplatesDir,
}

func TestHelmRender(t *testing.T) {
	e, err := NewRenderEngine(testChartDir, &testTeaChart, true, helmchart.Dependencies{})
	assert.NoError(t, err)

	_, err = e.Render(helm_values.Options{
		ValueFiles: []string{testValuesFile},
	}, false)
	assert.NoError(t, err)
}

func TestHelmRenderUsesTempDir(t *testing.T) {
	chart := values.TeaChart{ProjectDir: t.TempDir(), TempDir: t.TempDir()}
	e, err := NewRenderEngine(testChartDir, &chart, true, helmchart.Dependencies{})
	require.NoError(t, err)
	files, err := e.Render(helm_values.Options{ValueFiles: []string{testValuesFile}}, true)
	require.NoError(t, err)

	paths := e.GetConfigPaths(files)
	want := filepath.Join(chart.TempDir, "test_values.yaml")
	require.Contains(t, paths, want)
	for _, path := range paths {
		assert.FileExists(t, path)
	}
	data, err := os.ReadFile(want)
	require.NoError(t, err)
	assert.Contains(t, string(data), "TEMP_DIR="+chart.TempDir)
	assert.NoDirExists(t, filepath.Join(chart.ProjectDir, app.DefaultTempDirName))
}

func TestTeaChartDependencies(t *testing.T) {
	loaded, err := loader.Load(parentDir)
	require.NoError(t, err)
	require.Len(t, loaded.Metadata.Dependencies, 2)
	assert.Equal(t, "v1", loaded.Metadata.APIVersion)
	assert.Equal(t, "file://../sub", loaded.Metadata.Dependencies[0].Repository)

	chart := values.TeaChart{TempDir: t.TempDir()}
	e, err := NewRenderEngine(parentDir, &chart, true, helmchart.Dependencies{})
	require.NoError(t, err)
	files, err := e.Render(helm_values.Options{Values: []string{"secondary.image=custom"}}, true)
	require.NoError(t, err)
	assert.Contains(t, files["parent/templates/compose.yaml"], `PORT: "8080"`)
	primary := files["parent/charts/primary/templates/services/sub.yaml"]
	assert.Contains(t, primary, "web:")
	assert.Contains(t, primary, "image: nginx:alpine")
	assert.Contains(t, primary, "ROOT: parent")
	secondary := files["parent/charts/secondary/templates/services/sub.yaml"]
	assert.Contains(t, secondary, "backup:")
	assert.Contains(t, secondary, "image: custom")
	paths := e.GetConfigPaths(files)
	assert.Equal(t, []string{
		filepath.Join(chart.TempDir, "compose.yaml"),
		filepath.Join(chart.TempDir, "charts/primary/services/sub.yaml"),
		filepath.Join(chart.TempDir, "charts/secondary/services/sub.yaml"),
	}, paths)
	for _, p := range paths {
		assert.FileExists(t, p)
	}
	files["parent/templates/a.yml"] = "services: {}"
	files["parent/templates/z.yaml"] = "services: {}"
	assert.Equal(t, []string{
		filepath.Join(chart.TempDir, "a.yml"),
		filepath.Join(chart.TempDir, "compose.yaml"),
		filepath.Join(chart.TempDir, "z.yaml"),
		filepath.Join(chart.TempDir, "charts/primary/services/sub.yaml"),
		filepath.Join(chart.TempDir, "charts/secondary/services/sub.yaml"),
	}, e.GetConfigPaths(files))
	assert.NoDirExists(t, filepath.Join(parentDir, "charts"))
}

func chartArchive(t *testing.T, files map[string]string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "parent.tgz")
	f, err := os.Create(archive)
	require.NoError(t, err)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: "parent/" + name, Mode: 0644, Size: int64(len(content))}))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	require.NoError(t, f.Close())
	return archive
}

func TestSameChartCaseDistinctTemplates(t *testing.T) {
	archive := chartArchive(t, map[string]string{
		"Chart.yaml":         "name: parent\nversion: 1.0.0\n",
		"templates/App.yaml": "upper",
		"templates/app.yaml": "lower",
	})
	chart := values.TeaChart{TempDir: t.TempDir()}
	e, err := NewRenderEngine(archive, &chart, true, helmchart.Dependencies{})
	require.NoError(t, err)
	files, err := e.Render(helm_values.Options{}, true)
	require.NoError(t, err)
	require.Equal(t, "upper", files["parent/templates/App.yaml"])
	require.Equal(t, "lower", files["parent/templates/app.yaml"])
	require.FileExists(t, filepath.Join(chart.TempDir, "App.yaml"))
	require.FileExists(t, filepath.Join(chart.TempDir, "app.yaml"))
}

func TestConflictingTemplateDestinations(t *testing.T) {
	for _, tc := range []struct{ parent, child string }{
		{"charts/cache/compose.yaml", "compose.yaml"},
		{"charts/cache/Compose.yaml", "compose.yaml"},
		{"charts/cache/ς.yaml", "σ.yaml"},
		{"charts/cache", "compose.yaml"},
		{"charts/cache/ς", "σ/compose.yaml"},
		{"charts/cache/ς/compose.yaml", "σ"},
	} {
		t.Run(tc.parent, func(t *testing.T) {
			archive := chartArchive(t, map[string]string{
				"Chart.yaml":                         "name: parent\nversion: 1.0.0\n",
				"templates/independent.yaml":         "services: {}",
				"templates/" + tc.parent:             "from parent",
				"charts/cache/Chart.yaml":            "name: cache\nversion: 1.0.0\n",
				"charts/cache/templates/" + tc.child: "from child",
			})
			chart := values.TeaChart{TempDir: filepath.Join(t.TempDir(), "output")}
			e, err := NewRenderEngine(archive, &chart, true, helmchart.Dependencies{})
			require.NoError(t, err)
			_, err = e.Render(helm_values.Options{}, true)
			require.ErrorContains(t, err, "parent/templates/"+tc.parent)
			require.ErrorContains(t, err, "parent/charts/cache/templates/"+tc.child)
			require.NoDirExists(t, chart.TempDir)
		})
	}
}

func TestSiblingChartCaseConflicts(t *testing.T) {
	archive := chartArchive(t, map[string]string{
		"Chart.yaml":                      "name: parent\nversion: 1.0.0\n",
		"charts/cache/Chart.yaml":         "name: cache\nversion: 1.0.0\n",
		"charts/cache/templates/App.yaml": "first",
		"charts/cache/templates/app.yaml": "second",
		"charts/other/Chart.yaml":         "name: Cache\nversion: 1.0.0\n",
		"charts/other/templates/APP.yaml": "third",
	})
	chart := values.TeaChart{TempDir: filepath.Join(t.TempDir(), "output")}
	e, err := NewRenderEngine(archive, &chart, true, helmchart.Dependencies{})
	require.NoError(t, err)
	_, err = e.Render(helm_values.Options{}, true)
	require.ErrorContains(t, err, "parent/charts/cache/templates/")
	require.ErrorContains(t, err, "parent/charts/Cache/templates/APP.yaml")
	require.NoDirExists(t, chart.TempDir)
}

func TestDisabledDependencies(t *testing.T) {
	chart := values.TeaChart{TempDir: t.TempDir()}
	e, err := NewRenderEngine(parentDir, &chart, false, helmchart.Dependencies{})
	require.NoError(t, err)
	files, err := e.Render(helm_values.Options{Values: []string{"primary.enabled=false", "tags.replicas=false"}}, true)
	require.NoError(t, err)
	assert.Len(t, files, 2)
	assert.NoDirExists(t, filepath.Join(chart.TempDir, "charts"))
}

func TestOutputsDoesNotWrite(t *testing.T) {
	archive := chartArchive(t, map[string]string{
		"Chart.yaml":                      "name: parent\nversion: 1.0.0\n",
		"templates/start.sh":              "#!/bin/sh",
		"templates/compose.yaml":          "services: {}",
		"templates/empty.yaml":            "",
		"templates/www/index.html":        "hello",
		"charts/cache/Chart.yaml":         "name: cache\nversion: 1.0.0\n",
		"charts/cache/templates/app.yaml": "cache",
	})
	chart := values.TeaChart{TempDir: filepath.Join(t.TempDir(), "output")}
	e, err := NewRenderEngine(archive, &chart, true, helmchart.Dependencies{})
	require.NoError(t, err)
	files, err := e.Render(helm_values.Options{}, false)
	require.NoError(t, err)
	outputs, err := e.Outputs(files)
	require.NoError(t, err)
	require.Equal(t, []release.File{
		{Path: "charts/cache/app.yaml", Content: []byte("cache"), Mode: 0644},
		{Path: "compose.yaml", Content: []byte("services: {}"), Mode: 0644},
		{Path: "start.sh", Content: []byte("#!/bin/sh"), Mode: 0755},
		{Path: "www/index.html", Content: []byte("hello"), Mode: 0644},
	}, outputs)
	require.NoDirExists(t, chart.TempDir)

	require.NoError(t, helm.WriteFiles(chart.TempDir, outputs))
	for _, output := range outputs {
		content, err := os.ReadFile(filepath.Join(chart.TempDir, filepath.FromSlash(output.Path)))
		require.NoError(t, err)
		require.Equal(t, output.Content, content)
	}
}

func TestReservedOutputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reserved bool
	}{
		{"teachart-release.json", true},
		{"teachart-history", true},
		{"teachart-history/1.json", true},
		{"TeaChart-History/nested/compose.yaml", true},
		{"teachart-history.yaml", false},
		{"www/teachart-history/index.html", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := chartArchive(t, map[string]string{
				"Chart.yaml":           "name: parent\nversion: 1.0.0\n",
				"templates/" + tc.name: "content",
			})
			chart := values.TeaChart{TempDir: filepath.Join(t.TempDir(), "output")}
			e, err := NewRenderEngine(archive, &chart, true, helmchart.Dependencies{})
			require.NoError(t, err)
			_, err = e.Render(helm_values.Options{}, true)
			if !tc.reserved {
				require.NoError(t, err)
				require.FileExists(t, filepath.Join(chart.TempDir, filepath.FromSlash(tc.name)))
				return
			}
			require.ErrorContains(t, err, "parent/templates/"+tc.name+" conflicts with the release")
			require.NoDirExists(t, chart.TempDir)
		})
	}
}

func TestWriteFilesInPlace(t *testing.T) {
	dir := t.TempDir()
	write := func(content string, mode os.FileMode) os.FileInfo {
		require.NoError(t, helm.WriteFiles(dir, []release.File{{Path: "nested/run", Content: []byte(content), Mode: mode}}))
		path := filepath.Join(dir, "nested", "run")
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, content, string(data))
		info, err := os.Stat(path)
		require.NoError(t, err)
		return info
	}
	first := write("a longer first version", 0644)
	require.NoError(t, os.Chmod(filepath.Join(dir, "nested", "run"), 0640))
	second := write("second", 0755)
	require.True(t, os.SameFile(first, second))
	third := write("third", 0644)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0750), second.Mode().Perm())
		require.Equal(t, os.FileMode(0640), third.Mode().Perm())
	}
}

func TestWriteFilesWarnsAboutLostExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a writable file whose mode this user cannot change")
	}
	hook := &test.Hook{}
	hooks := logrus.LevelHooks{}
	hooks.Add(hook)
	original := logrus.StandardLogger().ReplaceHooks(hooks)
	defer logrus.StandardLogger().ReplaceHooks(original)

	dir := t.TempDir()
	script := filepath.Join(dir, "a.sh")
	// Everyone can write to the null device, but only root owns it.
	require.NoError(t, os.Symlink(os.DevNull, script))
	require.NoError(t, helm.WriteFiles(dir, []release.File{
		{Path: "a.sh", Content: []byte("echo a\n"), Mode: 0755},
		{Path: "b.txt", Content: []byte("b"), Mode: 0644},
	}))
	require.FileExists(t, filepath.Join(dir, "b.txt"))
	require.Len(t, hook.AllEntries(), 1)
	require.Equal(t, logrus.WarnLevel, hook.LastEntry().Level)
	require.Contains(t, hook.LastEntry().Message, script)
}

func TestWriteFilesRejectsUnsafeFiles(t *testing.T) {
	for _, file := range []release.File{
		{Path: "../outside", Mode: 0644},
		{Path: "/outside", Mode: 0644},
		{Path: "nested/../../outside", Mode: 0644},
		{Path: "", Mode: 0644},
		{Path: ".", Mode: 0644},
		{Path: "link", Content: []byte("target"), Mode: os.ModeSymlink | 0777},
	} {
		dir := filepath.Join(t.TempDir(), "output")
		require.Error(t, helm.WriteFiles(dir, []release.File{{Path: "compose.yaml", Mode: 0644}, file}), file.Path)
		require.NoDirExists(t, dir)
	}
}

func TestFileModeOfScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix permission bits")
	}
	dir := t.TempDir()
	require.NoError(t, helm.WriteFiles(dir, []release.File{{Path: "start.sh", Mode: 0755}, {Path: "compose.yaml", Mode: 0644}}))
	for name, executable := range map[string]bool{"start.sh": true, "compose.yaml": false} {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		require.Equal(t, executable, info.Mode()&0100 != 0)
	}
}
