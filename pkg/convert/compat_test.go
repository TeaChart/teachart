package convert

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/helmchart"
)

func TestPhaseOneChart(t *testing.T) {
	ch, err := helmchart.Load("../../tests/data/helm-chart", helmchart.Source{})
	require.NoError(t, err)
	rendered, err := helmchart.Render(ch, helmchart.RenderOptions{ReleaseName: "demo1"})
	require.NoError(t, err)
	var inputs []Input
	for _, m := range rendered.Manifests {
		inputs = append(inputs, Input(m))
	}
	result, err := Convert(inputs, Options{ProjectName: "demo1"})
	require.NoError(t, err)
	project := result.Project
	project.Extensions = nil
	for name, svc := range project.Services {
		svc.Extensions = nil
		project.Services[name] = svc
	}
	for name, v := range project.Volumes {
		v.Extensions = nil
		project.Volumes[name] = v
	}
	content, err := result.MarshalYAML()
	require.NoError(t, err)
	want, err := os.ReadFile("testdata/phase1/compose.yaml")
	require.NoError(t, err)
	require.Equal(t, string(want), string(content))
	paths, err := filepath.Glob("testdata/phase1/files/*/*")
	require.NoError(t, err)
	require.Len(t, result.Files, len(paths))
	for _, file := range result.Files {
		want, err := os.ReadFile(filepath.Join("testdata/phase1", file.Path))
		require.NoError(t, err)
		require.Equal(t, want, file.Content, file.Path)
	}
}
