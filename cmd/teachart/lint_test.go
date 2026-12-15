package cmd

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

func TestLint(t *testing.T) {
	ctx := context.Background()

	var out bytes.Buffer
	c := NewLintCmd(ctx, options.NewGlobalOptions(app.DefaultRepoDir))
	c.SetOut(&out)
	c.SetArgs(strings.Split("../../tests/data/chart -f ../../tests/data/values.yaml", " "))
	assert.NoError(t, c.Execute())
	assert.Contains(t, out.String(), "1 chart(s) linted, 0 chart(s) failed")
}

func TestLintDir(t *testing.T) {
	data, err := filepath.Abs("../../tests/data")
	require.NoError(t, err)
	chart := filepath.Join(data, "chart")
	values := filepath.Join(data, "values.yaml")
	t.Chdir(t.TempDir())

	for _, tc := range []struct {
		name   string
		args   []string
		paths  []string
		failed int
	}{
		{"dir only", []string{"--dir", chart, "-f", values}, []string{chart}, 0},
		{"append dir", []string{chart, "--dir", "missing", "-f", values}, []string{chart, "missing"}, 1},
		{"missing dir", []string{"--dir", "missing"}, []string{"missing"}, 1},
		{"duplicate", []string{chart, "--dir", chart, "-f", values}, []string{chart, chart}, 0},
		{"empty dir", []string{"--dir", ""}, []string{"."}, 1},
		{"no paths", nil, []string{"."}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _, err := runTeachart(t, append([]string{"lint"}, tc.args...)...)
			if tc.failed > 0 {
				require.ErrorContains(t, err, fmt.Sprintf("%d of %d", tc.failed, len(tc.paths)))
			} else {
				require.NoError(t, err)
			}

			var paths []string
			for line := range strings.SplitSeq(out, "\n") {
				if path, ok := strings.CutPrefix(line, "==> Linting "); ok {
					paths = append(paths, path)
				}
			}
			assert.Equal(t, tc.paths, paths)
			assert.Equal(t, fmt.Sprintf("%d chart(s) linted, %d chart(s) failed", len(tc.paths), tc.failed), lastLine(out))
		})
	}
}

func TestLintMissingPath(t *testing.T) {
	var out bytes.Buffer
	c := NewLintCmd(context.Background(), options.NewGlobalOptions(app.DefaultRepoDir))
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetArgs([]string{filepath.Join(t.TempDir(), "missing")})

	require.ErrorContains(t, c.Execute(), "1 of 1")
	assert.Contains(t, out.String(), "1 chart(s) linted, 1 chart(s) failed")
}

func TestLintMixedCharts(t *testing.T) {
	const chart = "../../tests/data/chart"
	missing := filepath.Join(t.TempDir(), "missing")
	var out bytes.Buffer
	c := NewLintCmd(context.Background(), options.NewGlobalOptions(app.DefaultRepoDir))
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetArgs([]string{chart, missing, "-f", "../../tests/data/values.yaml"})

	require.ErrorContains(t, c.Execute(), "1 of 2")
	assert.Equal(t, 2, strings.Count(out.String(), "==> Linting "))
	assert.Contains(t, out.String(), "==> Linting "+chart)
	assert.Contains(t, out.String(), "==> Linting "+missing)
	assert.Contains(t, out.String(), "2 chart(s) linted, 1 chart(s) failed")
}

func TestLintGiteaChart(t *testing.T) {
	ctx := context.Background()
	globalOpts := options.NewGlobalOptions(app.DefaultRepoDir)
	repoName := "lint-gitea"

	repoCmd := NewRepoCmd(ctx, globalOpts)
	repoCmd.SetArgs([]string{"add", repoName, "https://github.com/TeaChart/gitea", "--force"})
	t.Cleanup(func() {
		repoCmd.SetArgs([]string{"remove", repoName})
		assert.NoError(t, repoCmd.Execute())
	})
	assert.NoError(t, repoCmd.Execute())

	manager := repo.NewManager(globalOpts.GetRepoRootDir(), app.DefaultRemoteName)
	require.NoError(t, manager.Checkout(ctx, repoName, nil, repo.CheckOutOptions{Version: "latest"}))

	var out bytes.Buffer
	lintCmd := NewLintCmd(ctx, globalOpts)
	lintCmd.SetOut(&out)
	lintCmd.SetArgs([]string{filepath.Join(globalOpts.GetRepoRootDir(), repoName)})
	assert.NoError(t, lintCmd.Execute())
	assert.Contains(t, out.String(), "0 chart(s) failed")
}
