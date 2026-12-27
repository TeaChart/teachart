// Copyright © 2026 TeaChart Authors

package helmchart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOCIDependencyRejectsCredentials(t *testing.T) {
	loaders := map[string]func(string) error{
		"apiVersion: v2\n": func(dir string) error { _, err := Load(dir, Source{}); return err },
		"":                 func(dir string) error { _, err := Dependencies{}.LoadTeaChart(dir); return err },
	}
	for header, load := range loaders {
		for _, repository := range []string{
			"oci://url-user:url-s3cret@127.0.0.1:1/charts",
			"oci://url-s3cret@127.0.0.1:1/charts",
			"oci://url-user:url-s3/cret@127.0.0.1:1/charts",
		} {
			dir := t.TempDir()
			metadata := header + "name: parent\nversion: 1.0.0\ndependencies:\n  - {name: sub, version: 1.0.0, repository: \"" + repository + "\"}\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte(metadata), 0o644))
			err := load(dir)
			require.ErrorContains(t, err, "use command flags for credentials")
			for _, part := range []string{"url-user", "url-s3", "127.0.0.1"} {
				require.NotContains(t, err.Error(), part)
			}
		}
	}
}
