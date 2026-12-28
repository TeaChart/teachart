package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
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

func newLintChart(t *testing.T, filename, content string) string {
	t.Helper()
	chart := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("name: demo\nversion: 0.1.0\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(chart, "templates", filename), []byte(content), 0644))
	return chart
}

func TestLintRejectsChartWithoutComposeFiles(t *testing.T) {
	chart := newLintChart(t, "NOTES.txt", "Installation notes")
	project := t.TempDir()
	const config = "services:\n  unrelated:\n    image: busybox\n"
	require.NoError(t, os.WriteFile(filepath.Join(project, "compose.yaml"), []byte(config), 0644))

	out, err := executeRoot(t, "lint", chart, "--project-directory", project)
	require.EqualError(t, err, "1 of 1 chart(s) failed lint")
	require.Contains(t, out, "chart rendered no non-empty Compose files")
	require.Contains(t, out, "1 chart(s) linted, 1 chart(s) failed")
}

func requireLintRejects(t *testing.T, flag string, args ...string) {
	t.Helper()
	out, err := executeRoot(t, append([]string{"lint"}, args...)...)
	require.EqualError(t, err, flag+" cannot be used with `lint`, which only checks local charts")
	require.NotContains(t, out, "==> Linting")
	require.NotContains(t, out, "chart(s) linted")
}

func TestLintRejectsVersionAndCommit(t *testing.T) {
	chart := newLintChart(t, "compose.yaml", "services:\n  app:\n    image: busybox\n")
	missing := filepath.Join(t.TempDir(), "missing")

	out, err := executeRoot(t, "lint", chart)
	require.NoError(t, err, out)
	require.Contains(t, out, "1 chart(s) linted, 0 chart(s) failed")

	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"version", []string{chart, "--version", "v9.9.9"}, "--version"},
		{"version shorthand", []string{chart, "-v", "v9.9.9"}, "--version"},
		{"default version", []string{chart, "--version", "latest"}, "--version"},
		{"commit", []string{chart, "--commit", "deadbeef"}, "--commit"},
		{"empty commit", []string{chart, "--commit", ""}, "--commit"},
		{"both", []string{chart, "--commit", "deadbeef", "--version", "v9.9.9"}, "--version"},
		{"several paths", []string{chart, chart, "--version", "v9.9.9"}, "--version"},
		{"dir", []string{"--dir", chart, "--commit", "deadbeef"}, "--commit"},
		{"missing path", []string{missing, "--version", "v9.9.9"}, "--version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireLintRejects(t, tc.flag, tc.args...)
		})
	}
}

func TestLintRejectsPrivateKey(t *testing.T) {
	chart := newLintChart(t, "compose.yaml", "services:\n  app:\n    image: busybox\n")
	keyDir := t.TempDir()
	missing := filepath.Join(keyDir, "missing-key")
	existing := filepath.Join(keyDir, "key")
	require.NoError(t, os.WriteFile(existing, []byte("dummy"), 0600))

	out, err := executeRoot(t, "lint", chart)
	require.NoError(t, err, out)
	require.Contains(t, out, "1 chart(s) linted, 0 chart(s) failed")

	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"missing file", []string{chart, "--private-key", missing}, "--private-key"},
		{"existing file", []string{chart, "--private-key", existing}, "--private-key"},
		{"empty", []string{chart, "--private-key", ""}, "--private-key"},
		{"several paths", []string{chart, chart, "--private-key", missing}, "--private-key"},
		{"dir", []string{"--dir", chart, "--private-key", missing}, "--private-key"},
		{"with version", []string{"--private-key", missing, "--version", "v9.9.9", chart}, "--version"},
		{"with commit", []string{"--private-key", missing, "--commit", "deadbeef", chart}, "--commit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireLintRejects(t, tc.flag, tc.args...)
		})
	}
}

func TestLintHelp(t *testing.T) {
	out, err := executeRoot(t, "lint", "-h")
	require.NoError(t, err)
	description, flags, found := strings.Cut(out, "\nFlags:\n")
	require.True(t, found, out)
	require.Contains(t, description, "Only local charts are checked.")
	require.Regexp(t, `(?m)^\s+--repo string\s+Helm repository or registry whose host --username and --password are used for when fetching dependencies$`, flags)
	require.Regexp(t, `(?m)^\s+--password string\s+password for chart repo$`, flags)
	require.NotRegexp(t, `(?m)^\s+(-\w, )?--(version|commit|private-key)\b`, flags)
}

func TestLintResolvesEnvFileFromProjectDir(t *testing.T) {
	project := t.TempDir()
	const config = `services:
  app:
    image: busybox
    env_file: ./app.env
`
	chart := newLintChart(t, "compose.yaml", config)
	require.NoError(t, os.WriteFile(filepath.Join(project, "app.env"), []byte("LINT_SOURCE=from-project-dir\n"), 0644))

	out, err := executeRoot(t, "lint", chart, "--project-directory", project)
	require.NoError(t, err, out)
	require.Contains(t, out, "from-project-dir")
}

func TestLintUsesSystemTempDir(t *testing.T) {
	chart, err := filepath.Abs("../../tests/data/chart")
	require.NoError(t, err)
	values, err := filepath.Abs("../../tests/data/values.yaml")
	require.NoError(t, err)
	cwd, project, temp := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}
	args := []string{"lint", chart, "--project-directory", project, "--temp-dir-name=.gen", "-f"}
	out, err := executeRoot(t, append(args, values)...)
	require.NoError(t, err, out)
	require.Contains(t, out, "1 chart(s) linted, 0 chart(s) failed")
	require.Contains(t, out, "teachart-lint")
	_, err = executeRoot(t, append(args, "missing-values.yaml")...)
	require.EqualError(t, err, "1 of 1 chart(s) failed lint")
	for _, dir := range []string{cwd, project, temp} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, entries, dir)
	}

	_, err = executeRoot(t, append(args, values, "--debug")...)
	require.NoError(t, err)
	entries, err := os.ReadDir(temp)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	path := filepath.Join(temp, entries[0].Name())
	data, err := os.ReadFile(filepath.Join(path, "test_values.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(data), "TEMP_DIR="+path)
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

	root, err := globalOpts.RepoRootDir()
	require.NoError(t, err)
	manager := repo.NewManager(root, app.DefaultRemoteName)
	require.NoError(t, manager.Checkout(ctx, repoName, nil, repo.CheckOutOptions{Version: "latest"}))

	adminPassword, dbPassword := rand.Text(), rand.Text()
	var out bytes.Buffer
	globalOpts.Quiet = true
	lintCmd := NewLintCmd(ctx, globalOpts)
	lintCmd.SetOut(&out)
	lintCmd.SetArgs([]string{filepath.Join(root, repoName),
		"--set", "gitea.admin.password=" + adminPassword, "--set", "postgresql.auth.password=" + dbPassword})
	assert.NoError(t, lintCmd.Execute())
	// Lint errors can quote rendered values even in quiet mode.
	redact := strings.NewReplacer(adminPassword, "[redacted]", dbPassword, "[redacted]")
	assert.Contains(t, redact.Replace(out.String()), "0 chart(s) failed")
}
