package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/values"
	helm_values "helm.sh/helm/v3/pkg/cli/values"
)

const testChartDir = "../../tests/data/chart"
const testValuesFile = "../../tests/data/values.yaml"

var testTeaChart = values.TeaChart{
	ProjectName: "test",
	ProjectDir:  "",
	TempDir:     app.DefaultTemplatesDir,
}

func TestHelmRender(t *testing.T) {
	e, err := NewRenderEngine(testChartDir, &testTeaChart, true)
	assert.NoError(t, err)

	_, err = e.Render(helm_values.Options{
		ValueFiles: []string{testValuesFile},
	}, false)
	assert.NoError(t, err)
}

func TestHelmRenderUsesTempDir(t *testing.T) {
	chart := values.TeaChart{ProjectDir: t.TempDir(), TempDir: t.TempDir()}
	e, err := NewRenderEngine(testChartDir, &chart, true)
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
