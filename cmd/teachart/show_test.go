// Copyright © 2024 TeaChart Authors

package cmd

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestShowLocalChart(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  string
		args []string
	}{
		{"teachart", teachartChartDir, []string{"--dir", teachartChartDir}},
		{"helm", helmChartDir, []string{helmChartDir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for command, file := range map[string]string{"values": "values.yaml", "chart": "Chart.yaml"} {
				want, err := os.ReadFile(filepath.Join(tc.dir, file))
				require.NoError(t, err)
				out, err := executeRoot(t, append([]string{"show", command}, tc.args...)...)
				require.NoError(t, err)
				require.Equal(t, string(want), out)
			}
		})
	}
}

func TestShowPackagedChart(t *testing.T) {
	const metadata = `# chart metadata
apiVersion: v2
name: demo
version: 1.0.0
dependencies:
  - name: missing
    version: 1.0.0
    repository: file://../missing
`
	const values = "# default settings\nreplicas: 2"
	file, err := os.Create(filepath.Join(t.TempDir(), "demo-1.0.0.tgz"))
	require.NoError(t, err)
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.AddFS(fstest.MapFS{
		"demo/Chart.yaml":  {Data: []byte(metadata)},
		"demo/values.yaml": {Data: []byte(values)},
	}))
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	require.NoError(t, file.Close())

	for command, want := range map[string]string{"values": values, "chart": metadata} {
		out, err := executeRoot(t, "show", command, file.Name())
		require.NoError(t, err)
		require.Equal(t, want, out)
	}
}

func TestShowMissingValues(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte("name: demo\nversion: 1.0.0\n"), 0o600))
	out, err := executeRoot(t, "show", "values", "--dir", dir, "--chart-type", "teachart")
	require.NoError(t, err)
	require.Empty(t, out)
}
