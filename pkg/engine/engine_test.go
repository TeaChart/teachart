package engine

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/helmchart"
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
