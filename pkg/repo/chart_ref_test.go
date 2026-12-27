// Copyright © 2026 TeaChart Authors

package repo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/helmchart"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestGitChartPath(t *testing.T) {
	t.Run("split", func(t *testing.T) {
		for ref, want := range map[string]ChartRef{
			"demo":               {Repo: "demo"},
			"demo//charts/web":   {Repo: "demo", Dir: "charts/web"},
			"demo//web/":         {Repo: "demo", Dir: "web"},
			"demo//charts/web//": {Repo: "demo", Dir: "charts/web"},
			"git+https://example.org/team/charts.git":              {Repo: "git+https://example.org/team/charts.git"},
			"git+https://example.org/team/charts.git//charts/web/": {Repo: "git+https://example.org/team/charts.git", Dir: "charts/web"},
			"git+https://example.org//web":                         {Repo: "git+https://example.org", Dir: "web"},
			"git+https://example.org":                              {Repo: "git+https://example.org"},
			"git+ssh://git@example.org:22/charts.git//charts/web":  {Repo: "git+ssh://git@example.org:22/charts.git", Dir: "charts/web"},
			"git+file:///srv/charts//charts/web":                   {Repo: "git+file:///srv/charts", Dir: "charts/web"},
			"git+file:////server/charts//web":                      {Repo: "git+file:////server/charts", Dir: "web"},
			"git+file:///srv/charts//my%20charts/web":              {Repo: "git+file:///srv/charts", Dir: "my charts/web"},
			"./demo//web":                    {Repo: "./demo//web"},
			"//user:secret@example.org/demo": {Repo: "//user:secret@example.org/demo"},
			"user:secret@example.org//demo":  {Repo: "user:secret@example.org//demo"},
		} {
			got, err := ParseChartRef(ref)
			require.NoError(t, err, ref)
			require.Equal(t, want, got, ref)
		}
		require.Equal(t, "demo//charts/web", ChartRef{Repo: "demo", Dir: "charts/web"}.String())
		require.Equal(t, "demo", ChartRef{Repo: "demo"}.String())
	})

	t.Run("reject", func(t *testing.T) {
		for _, repository := range []string{"demo", "git+https://example.org/charts.git", "git+ssh://git@example.org/charts.git", "git+file:///srv/charts"} {
			for _, dir := range []string{
				"", "/", "..", "../web", "charts/../web", "charts/..", ".", "./web", "charts//web",
				`charts\web`, `..\web`, "/charts/web", "C:/web", "c:", ".git", ".git/hooks", "charts/.GIT/web", ".git./web",
			} {
				_, err := ParseChartRef(repository + "//" + dir)
				require.ErrorIs(t, err, ErrInvalidChartDir, "%s//%s", repository, dir)
			}
		}
		for _, dir := range []string{"%2e%2e/web", "%2Fweb", "charts%5Cweb", "%zz", "web?ref=v1", "web#v1"} {
			_, err := ParseChartRef("git+https://example.org/charts.git//" + dir)
			require.ErrorIs(t, err, ErrInvalidChartDir, dir)
		}
	})

	t.Run("checkout", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "repo")
		writeFile(t, filepath.Join(root, "charts/web/Chart.yaml"), "name: web")
		writeFile(t, filepath.Join(root, "file"), "")
		writeFile(t, filepath.Join(root, "empty/README.md"), "")
		require.NoError(t, checkChartDir(root, "charts/web"))
		for _, dir := range []string{"charts/db", "db/web", "file", "file/web"} {
			err := checkChartDir(root, dir)
			require.ErrorIs(t, err, ErrChartDirNotFound, dir)
			require.ErrorContains(t, err, dir)
		}
		require.ErrorIs(t, checkChartDir(root, "empty"), ErrNotChart)
	})

	t.Run("symlinks", func(t *testing.T) {
		parent := t.TempDir()
		root, outside := filepath.Join(parent, "repo"), filepath.Join(parent, "outside")
		writeFile(t, filepath.Join(root, "charts/web/Chart.yaml"), "name: web")
		writeFile(t, filepath.Join(root, ".git/web/Chart.yaml"), "name: web")
		writeFile(t, filepath.Join(outside, "web/Chart.yaml"), "name: web")
		for link, target := range map[string]string{
			"inside": "charts/web", "direct": filepath.Join("..", "outside", "web"), "absolute": filepath.Join(outside, "web"),
			"parent": filepath.Join("..", "outside"), "internals": ".git",
		} {
			if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
				t.Skipf("cannot create symlinks: %v", err)
			}
		}
		require.NoError(t, checkChartDir(root, "inside"))
		for _, dir := range []string{"direct", "absolute", "parent/web", "internals/web"} {
			require.ErrorIs(t, checkChartDir(root, dir), ErrInvalidChartDir, dir)
		}
	})

	t.Run("existing local path", func(t *testing.T) {
		t.Chdir(t.TempDir())
		source := helmchart.Source{Ref: "demo//charts/web"}
		require.Equal(t, helmchart.SourceGit, source.Kind())
		require.NoError(t, os.MkdirAll("demo/charts/web", 0o755))
		require.Equal(t, helmchart.SourceLocal, source.Kind())
	})
}
