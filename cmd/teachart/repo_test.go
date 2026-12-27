// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

type repoFixture struct {
	t      *testing.T
	global *options.GlobalOptions
	dir    string
	url    string
	root   string
	legacy string
	day    int
}

const commandProcessEnv = "TEACHART_TEST_COMMAND_PROCESS"

func TestMain(m *testing.M) {
	if os.Getenv(commandProcessEnv) != "" {
		os.Exit(runCommandProcess())
	}
	os.Exit(runTests(m))
}

func runCommandProcess() int {
	root, err := NewRootCmd(context.Background(), options.NewGlobalOptions(app.DefaultRepoDir))
	if err == nil {
		err = root.Execute()
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "teachart-test-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	setenv := func(key, value string) {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	// The Docker client looks for its contexts in the real home directory.
	if home, err := os.UserHomeDir(); err == nil && os.Getenv("DOCKER_CONFIG") == "" {
		setenv("DOCKER_CONFIG", filepath.Join(home, ".docker"))
	}
	setUserDirs(setenv, dir)
	return m.Run()
}

func setUserDirs(setenv func(key, value string), dir string) {
	setenv("HOME", dir)
	setenv("LOCALAPPDATA", dir)
	setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
}

func newRepoFixture(t *testing.T, branch string) *repoFixture {
	t.Helper()
	dir := t.TempDir()
	path := "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	f := &repoFixture{t: t, dir: dir, url: (&url.URL{Scheme: "file", Path: path}).String()}
	setUserDirs(t.Setenv, t.TempDir())
	exe, err := os.Executable()
	require.NoError(t, err)
	install, err := os.MkdirTemp(filepath.Dir(exe), "repo-test-*")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(install)) })
	f.global = options.NewGlobalOptions(filepath.Join(filepath.Base(install), "repos"))
	f.legacy = f.global.LegacyRepoRootDir()
	f.root, err = f.global.RepoRootDir()
	require.NoError(t, err)
	f.git("init", "-b", branch)
	f.git("config", "uploadpack.allowReachableSHA1InWant", "true")
	return f
}

func (f *repoFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	date := fmt.Sprintf("2026-01-%02dT00:00:00Z", f.day+1)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_COMMITTER_NAME=test", "GIT_AUTHOR_EMAIL=test@example.org",
		"GIT_COMMITTER_EMAIL=test@example.org", "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	require.NoError(f.t, err, string(out))
	return strings.TrimSpace(string(out))
}

func (f *repoFixture) commit(chart string) string {
	f.t.Helper()
	f.day++
	if chart != "" {
		require.NoError(f.t, os.WriteFile(filepath.Join(f.dir, "Chart.yaml"), []byte(chart), 0644))
		f.git("add", "Chart.yaml")
	}
	f.git("commit", "--allow-empty", "-m", "chart")
	return f.git("rev-parse", "HEAD")
}

func (f *repoFixture) run(args ...string) (string, error) {
	var out bytes.Buffer
	cmd := NewRepoCmd(f.t.Context(), f.global)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return strings.TrimSpace(out.String()), err
}

func (f *repoFixture) success(args ...string) string {
	f.t.Helper()
	out, err := f.run(args...)
	require.NoError(f.t, err, out)
	return out
}

func (f *repoFixture) checkout(name, version, commit string) error {
	chart := &options.ChartOptions{Version: version, Commit: commit}
	_, _, err := checkoutGitChart(f.t.Context(), f.global, chart, name, "checkout failed")
	return err
}

func (f *repoFixture) requireAdded(version string, flags ...string) {
	f.t.Helper()
	want := "adding repo `demo` from " + f.url + "\nrepo `demo` added, checked out " + version
	require.Equal(f.t, want, f.success(append([]string{"add", "demo", f.url}, flags...)...))
}

func (f *repoFixture) chart(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, name, "Chart.yaml"))
	require.NoError(f.t, err)
	return string(data)
}

func TestRepoRelativePath(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: original")
	t.Chdir(filepath.Dir(f.dir))
	relative := "./" + filepath.Base(f.dir)
	f.success("add", "demo", relative)
	f.commit("name: updated")
	f.git("tag", "v2")
	t.Chdir(t.TempDir())
	require.Equal(t, "repo `demo` updated, latest tag: v2", f.success("update", "demo"))
	require.Contains(t, f.success("list"), f.dir)
	require.NoError(t, f.checkout("demo", "latest", ""))
	require.Equal(t, "name: updated", f.chart("demo"))
}

func TestRepoCommands(t *testing.T) {
	f := newRepoFixture(t, "main")
	root := f.root
	require.Contains(t, f.success("--help"), "repo add|remove|list|update")
	for _, subcommand := range []string{"add", "update"} {
		help := f.success(subcommand, "--help")
		for _, flag := range []string{"-u, --username", "--password", "--private-key"} {
			require.Contains(t, help, flag)
		}
		for _, flag := range []string{"--repo", "--version", "--commit"} {
			require.NotContains(t, help, flag)
		}
	}
	require.Equal(t, noRepositories, f.success("list"))
	require.Equal(t, noRepositories, f.success("update"))
	for _, name := range []string{"", ".", "..", ".hidden", "a/b", `a\b`} {
		_, err := f.run("add", name, f.url)
		require.ErrorIs(t, err, repo.ErrInvalidName)
		_, err = f.run("remove", name)
		require.ErrorIs(t, err, repo.ErrInvalidName)
		_, err = f.run("update", name)
		require.ErrorIs(t, err, repo.ErrInvalidName)
	}
	_, err := f.run("add", "bad", f.url, "-u", "user", "--password", "", "--private-key", filepath.Join(f.dir, "missing-key"))
	require.ErrorContains(t, err, "missing-key")
	require.NoDirExists(t, root)
	require.ErrorContains(t, f.checkout("neveradded", "", ""), "repo `neveradded` does not exist. use `repo add`")
	f.commit("name: first")
	require.Equal(t, "adding repo `z` from "+f.url+"\nrepo `z` added, checked out main", f.success("add", "z", f.url))
	_, err = f.run("add", "z", f.url)
	require.EqualError(t, err, "repo `z` already exists. use --force/-f to overwrite the repo.")
	f.commit("name: second")
	f.success("add", "a", f.url)
	require.Equal(t, "repo `a` updated, latest tag: none\nrepo `z` updated, latest tag: none", f.success("update"))
	require.Equal(t, "name: first", f.chart("z"))
	require.NoError(t, f.checkout("z", "latest", ""))
	require.Equal(t, "name: second", f.chart("z"))
	legacy := repo.NewClient(filepath.Join(root, "legacy"), repo.NewClientOptions{})
	require.NoError(t, legacy.Init(f.url))
	stale := time.Now().Add(-2 * time.Hour)
	for _, prefix := range []string{".tmp-z-", ".old-.tmp-z-"} {
		old := filepath.Join(root, prefix+"stale")
		require.NoError(t, os.Mkdir(old, 0755))
		require.NoError(t, os.Chtimes(old, stale, stale))
		require.NoError(t, os.Mkdir(filepath.Join(root, prefix+"recent"), 0755))
	}
	require.Equal(t, []string{"NAME", "URL", "VERSION", "a", f.url, "main", "legacy", f.url, "-", "z", f.url, "main"}, strings.Fields(f.success("list")))
	f.success("update", "legacy")
	require.NoError(t, f.checkout("legacy", "latest", ""))
	f.success("add", "z", f.url, "-f")
	for _, prefix := range []string{".tmp-z-", ".old-.tmp-z-"} {
		require.NoDirExists(t, filepath.Join(root, prefix+"stale"))
		require.DirExists(t, filepath.Join(root, prefix+"recent"))
	}
	require.Equal(t, "repo z removed", f.success("remove", "z"))
	_, err = f.run("remove", "z")
	require.EqualError(t, err, "repo `z` does not exist in "+root)
}

func TestRepoUpdateValidationAndBrokenRepo(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: before")
	f.success("add", "working", f.url)
	f.commit("name: after")
	f.git("tag", "v2")
	out, err := f.run("update", "working", "..")
	require.ErrorIs(t, err, repo.ErrInvalidName)
	require.Empty(t, out)
	require.NoError(t, f.checkout("working", "latest", ""))
	require.Equal(t, "name: before", f.chart("working"))

	broken := filepath.Join(f.root, "broken")
	require.NoError(t, os.Mkdir(broken, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(broken, ".git"), []byte("invalid"), 0644))
	out, err = f.run("update")
	require.EqualError(t, err, "failed to update repos: broken")
	require.Contains(t, out, "repo `broken` update failed")
	require.Contains(t, out, "repo `working` updated, latest tag: v2")
	require.Equal(t, []string{"NAME", "URL", "VERSION", "working", f.url, "main"}, strings.Fields(f.success("list")))
	require.NoError(t, f.checkout("working", "latest", ""))
	require.Equal(t, "name: after", f.chart("working"))
	require.Equal(t, "repo broken removed", f.success("remove", "broken"))
	require.NoDirExists(t, broken)
	require.Equal(t, "repo `working` updated, latest tag: v2", f.success("update"))
	require.NoError(t, os.WriteFile(broken, []byte("keep"), 0644))
	_, err = f.run("remove", "broken")
	require.ErrorContains(t, err, "does not exist")
	require.FileExists(t, broken)
}

func TestRepoUpdateMissingRemoteURL(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: before")
	f.success("add", "broken", f.url)
	f.success("add", "working", f.url)
	config := filepath.Join(f.root, "broken", ".git", "config")
	f.git("config", "--file", config, "--unset-all", "remote.origin.url")
	f.commit("name: after")
	f.git("tag", "v2")
	out, err := f.run("update")
	require.EqualError(t, err, "failed to update repos: broken")
	require.Contains(t, out, "repo `broken` update failed: remote \"origin\" has no URL")
	require.Contains(t, out, "repo `working` updated, latest tag: v2")
	require.NoError(t, f.checkout("working", "latest", ""))
	require.Equal(t, "name: after", f.chart("working"))
}

func TestRepoRemoveClearsBackups(t *testing.T) {
	f := newRepoFixture(t, "main")
	root := f.root
	f.commit("name: original")
	f.success("add", "demo", f.url)
	backup := filepath.Join(root, ".old-.tmp-demo-123")
	require.NoError(t, os.Mkdir(backup, 0755))
	require.NoError(t, os.Rename(filepath.Join(root, "demo"), filepath.Join(backup, "repo")))
	f.commit("name: replacement")
	f.success("add", "replacement", f.url)
	require.NoError(t, os.Rename(filepath.Join(root, "replacement"), filepath.Join(root, "demo")))
	tmp := filepath.Join(root, ".tmp-demo-456")
	other := filepath.Join(root, ".old-.tmp-demo-other-123")
	require.NoError(t, os.Mkdir(tmp, 0755))
	require.NoError(t, os.Mkdir(other, 0755))
	f.success("remove", "demo")
	require.NoDirExists(t, backup)
	require.NoDirExists(t, tmp)
	require.DirExists(t, other)
	f.commit("name: fresh")
	f.success("add", "demo", f.url)
	require.Equal(t, "name: fresh", f.chart("demo"))
}

func TestRepoRecoverBackup(t *testing.T) {
	f := newRepoFixture(t, "main")
	root := f.root
	dest := filepath.Join(root, "demo")
	f.commit("name: original")
	f.success("add", "demo", f.url)
	backup := func(suffix string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(root, ".old-.tmp-demo-"+suffix)
		require.NoError(t, os.Mkdir(path, 0755))
		require.NoError(t, os.Rename(dest, filepath.Join(path, "repo")))
		stamp := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(path, stamp, stamp))
		return path
	}
	newest := backup("a", 2*time.Hour)
	require.NoError(t, os.Mkdir(dest, 0755))
	older := backup("z", 3*time.Hour)
	empty := filepath.Join(root, ".old-.tmp-demo-empty")
	require.NoError(t, os.Mkdir(empty, 0755))
	stale := time.Now().Add(-90 * time.Minute)
	for _, suffix := range []string{"stale", "invalid"} {
		path := filepath.Join(root, ".old-.tmp-demo-"+suffix)
		require.NoError(t, os.Mkdir(path, 0755))
		if suffix == "invalid" {
			require.NoError(t, os.WriteFile(filepath.Join(path, "repo"), nil, 0644))
		}
		require.NoError(t, os.Chtimes(path, stale, stale))
	}
	_, err := f.run("add", "demo", f.url)
	require.EqualError(t, err, "repo `demo` already exists. use --force/-f to overwrite the repo.")
	require.Equal(t, "name: original", f.chart("demo"))
	require.NoDirExists(t, newest)
	require.DirExists(t, empty)
	require.NoDirExists(t, filepath.Join(root, ".old-.tmp-demo-stale"))
	require.NoDirExists(t, filepath.Join(root, ".old-.tmp-demo-invalid"))
	require.DirExists(t, filepath.Join(older, "repo"))

	_, err = f.run("add", "demo", f.url+"/missing", "-f")
	require.Error(t, err)
	require.NoDirExists(t, older)
	require.Equal(t, "name: original", f.chart("demo"))
	backup("recent", time.Minute)
	_, err = f.run("add", "demo", f.url+"/missing", "-f")
	require.Error(t, err)
	require.Equal(t, "name: original", f.chart("demo"))
}

func TestRepoNestedTags(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: release")
	f.git("tag", "-a", "inner", "-m", "inner")
	f.git("tag", "-a", "outer", "-m", "outer", "inner")
	f.git("tag", "-d", "inner")
	f.commit("name: tip")
	f.git("tag", "blob", "HEAD:Chart.yaml")
	f.git("tag", "-a", "tree", "-m", "tree", "HEAD^{tree}")
	require.Contains(t, f.success("add", "demo", f.url), "checked out outer")
	require.Equal(t, "name: release", f.chart("demo"))
	require.Contains(t, f.success("update"), "latest tag: outer")
	require.Contains(t, f.success("list"), "outer")
	require.NoError(t, f.checkout("demo", "outer", ""))
	require.ErrorContains(t, f.checkout("demo", "blob", ""), "does not point to a commit")
}

func TestRepoLatestStableTag(t *testing.T) {
	f := newRepoFixture(t, "main")
	stable := f.commit("name: stable")
	f.git("tag", "v2.0.0")
	f.commit("name: patch")
	f.git("tag", "v1.0.5")
	f.commit("name: candidate")
	f.git("tag", "v2.1.0-rc.1")
	f.requireAdded("v2.0.0")
	require.Equal(t, "name: stable", f.chart("demo"))
	require.Equal(t, "repo `demo` updated, latest tag: v2.0.0", f.success("update", "demo"))
	for _, version := range []string{"", "latest"} {
		require.NoError(t, f.checkout("demo", "v2.1.0-rc.1", ""))
		require.Equal(t, "name: candidate", f.chart("demo"))
		require.NoError(t, f.checkout("demo", version, ""))
		require.Equal(t, "name: stable", f.chart("demo"))
	}
	require.NoError(t, f.checkout("demo", "v1.0.5", ""))
	require.Equal(t, "name: patch", f.chart("demo"))
	require.NoError(t, f.checkout("demo", "v2.1.0-rc.1", stable))
	require.Equal(t, "name: stable", f.chart("demo"))
}

func TestRepoOnlyPrereleaseTags(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: rc-2")
	f.git("tag", "v1.0.0-rc.2")
	f.commit("name: rc-1")
	f.git("tag", "v1.0.0-rc.1")
	f.requireAdded("v1.0.0-rc.2")
	require.Equal(t, "name: rc-2", f.chart("demo"))
	f.commit("name: stable")
	f.git("tag", "v0.9.0")
	require.Equal(t, "repo `demo` updated, latest tag: v0.9.0", f.success("update", "demo"))
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: stable", f.chart("demo"))
}

func TestRepoNonSemverTags(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: earlier")
	f.git("tag", "stable-b")
	f.commit("name: later")
	f.git("tag", "stable-a")
	f.requireAdded("stable-a")
	require.Equal(t, "name: later", f.chart("demo"))
	require.Equal(t, "repo `demo` updated, latest tag: stable-a", f.success("update", "demo"))
}

func TestRepoTagsOnSameCommit(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	f.git("tag", "v1.0.0")
	f.git("tag", "v1.0.0-rc.1")
	f.requireAdded("v1.0.0")
	require.Equal(t, "v1.0.0", f.version("demo"))
}

func TestRepoSkipsVersionTagWithoutCommit(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: release")
	f.git("tag", "v1.0.0")
	f.commit("name: tip")
	f.git("tag", "v9.0.0", "HEAD:Chart.yaml")
	f.requireAdded("v1.0.0")
	require.Equal(t, "name: release", f.chart("demo"))
	require.Equal(t, "repo `demo` updated, latest tag: v1.0.0", f.success("update", "demo"))
	f.git("tag", "-d", "v1.0.0")
	f.requireAdded("main", "-f")
	require.Equal(t, "name: tip", f.chart("demo"))
}

func TestRepoWithdrawnTag(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: remaining")
	f.git("tag", "v1.1.0")
	f.commit("name: withdrawn")
	f.git("tag", "v2.0.0")
	f.commit("name: patch")
	f.git("tag", "v1.0.1")
	f.requireAdded("v2.0.0")
	f.git("tag", "-d", "v2.0.0")
	require.Equal(t, "repo `demo` updated, latest tag: v2.0.0", f.success("update", "demo"))
	require.NoError(t, f.checkout("demo", "latest", ""))
	require.Equal(t, "name: withdrawn", f.chart("demo"))
	f.requireAdded("v1.1.0", "-f")
	require.Equal(t, "name: remaining", f.chart("demo"))
}

func TestRepoRejectsLowercaseChartFilename(t *testing.T) {
	f := newRepoFixture(t, "main")
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "chart.yaml"), []byte("name: demo"), 0644))
	f.git("add", "chart.yaml")
	f.commit("")
	_, err := f.run("add", "demo", f.url)
	require.ErrorIs(t, err, repo.ErrNotChart)
	require.ErrorContains(t, err, "Chart.yaml")
	require.NoDirExists(t, filepath.Join(f.root, "demo"))
}

func TestRepoRollback(t *testing.T) {
	f := newRepoFixture(t, "master")
	f.commit("")
	_, err := f.run("add", "bad", f.url)
	require.ErrorIs(t, err, repo.ErrNotChart)
	f.git("tag", "v1")
	f.commit("name: valid")
	_, err = f.run("add", "bad", f.url)
	require.ErrorIs(t, err, repo.ErrNotChart)
	require.ErrorContains(t, err, "Chart.yaml")
	f.git("tag", "v2")
	f.success("add", "saved", f.url)
	f.commit("name: [")
	f.git("tag", "v3")
	_, err = f.run("add", "saved", f.url, "-f")
	require.ErrorIs(t, err, repo.ErrNotChart)
	f.commit("name: demo\n---\nversion: [")
	f.git("tag", "v4")
	_, err = f.run("add", "saved", f.url, "-f")
	require.ErrorIs(t, err, repo.ErrNotChart)
	require.ErrorContains(t, err, "Chart.yaml")
	require.Equal(t, "name: valid", f.chart("saved"))
	_, err = f.run("add", "saved", f.url+"/missing", "-f")
	require.Error(t, err)
	require.Equal(t, "name: valid", f.chart("saved"))
	require.Equal(t, []string{"NAME", "URL", "VERSION", "saved", f.url, "v2"}, strings.Fields(f.success("list")))
	entries, err := os.ReadDir(f.root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestRepoExplicitTagRequiresExactMatch(t *testing.T) {
	f := newRepoFixture(t, "main")
	original := f.commit("name: original")
	f.git("tag", "v1")
	f.success("add", "demo", f.url)
	f.commit("name: replacement")
	f.git("tag", "-d", "v1")
	f.git("tag", "V1")
	f.git("branch", "refs/tags/v9")
	require.ErrorContains(t, f.checkout("demo", "V1", ""), `tag "V1" collides with existing local tag "v1"`)
	require.ErrorContains(t, f.checkout("demo", "v9", ""), `fetch tag "v9": tag not found`)
	local := filepath.Join(f.root, "demo")
	_, statErr := os.Stat(filepath.Join(local, ".git", "refs", "tags", "V1"))
	out, err := f.run("update", "demo")
	if statErr == nil {
		require.ErrorContains(t, err, "failed to update repos: demo")
		require.Contains(t, out, `tag "V1" collides with existing local tag "v1"`)
		require.Equal(t, original, f.git("-C", local, "rev-parse", "refs/remotes/origin/main"))
	} else {
		require.ErrorIs(t, statErr, os.ErrNotExist)
		require.NoError(t, err)
		require.NoError(t, f.checkout("demo", "V1", ""))
		require.Equal(t, "name: replacement", f.chart("demo"))
	}
	require.NoError(t, f.checkout("demo", "v1", ""))
	require.Equal(t, "name: original", f.chart("demo"))
}

func TestRepoCommitWithoutSHAWants(t *testing.T) {
	t.Run("default", func(t *testing.T) { testRepoCommitFallback(t, false) })
	t.Run("tip-only", func(t *testing.T) { testRepoCommitFallback(t, true) })
}

func testRepoCommitFallback(t *testing.T, tipOnly bool) {
	f := newRepoFixture(t, "main")
	f.git("config", "--unset", "uploadpack.allowReachableSHA1InWant")
	if tipOnly {
		f.git("config", "uploadpack.allowTipSHA1InWant", "true")
	}
	first := f.commit("name: first")
	middle := f.commit("name: middle")
	tip := f.commit("name: tip")
	f.git("tag", "v1")
	f.success("add", "demo", f.url)
	local := filepath.Join(f.root, "demo")
	require.ErrorIs(t, f.checkout("demo", "", middle[:7]), repo.ErrInvalidCommit)
	require.NoError(t, f.checkout("demo", "", middle))
	require.Empty(t, f.git("-C", local, "for-each-ref", "refs/teachart/lookup"))
	require.Equal(t, "name: middle", f.chart("demo"))
	require.NoError(t, f.checkout("demo", "", first[:7]))
	require.Equal(t, "name: first", f.chart("demo"))
	f.commit("name: next")
	f.git("tag", "v2")
	missing := strings.Repeat("b", 40)
	require.ErrorContains(t, f.checkout("demo", "", missing), "cannot find commit "+missing)
	require.Empty(t, f.git("-C", local, "for-each-ref", "refs/teachart/lookup"))
	require.Equal(t, "v1", f.git("-C", local, "tag", "--list"))
	require.Equal(t, tip, f.git("-C", local, "rev-parse", "refs/remotes/origin/main"))
	require.NoError(t, f.checkout("demo", "latest", ""))
	require.Equal(t, "name: tip", f.chart("demo"))
}

func TestRepoCommitInOtherBranch(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.git("config", "--unset", "uploadpack.allowReachableSHA1InWant")
	f.commit("name: base")
	f.success("add", "demo", f.url)
	local := filepath.Join(f.root, "demo")
	refs := f.git("-C", local, "for-each-ref")
	f.git("checkout", "-b", "feature/demo")
	id := f.commit("name: historical")
	f.commit("name: tip")
	require.NoError(t, f.checkout("demo", "", id))
	require.Equal(t, "name: historical", f.chart("demo"))
	require.Equal(t, refs, f.git("-C", local, "for-each-ref"))
}

func TestRepoCommitInTagHistory(t *testing.T) {
	for _, branch := range []string{"main", "master"} {
		t.Run(branch, func(t *testing.T) {
			f := newRepoFixture(t, branch)
			f.git("config", "--unset", "uploadpack.allowReachableSHA1InWant")
			f.commit("name: base")
			f.git("checkout", "-b", "release")
			id := f.commit("name: historical")
			f.commit("name: tagged")
			f.git("tag", "-a", "v1", "-m", "release")
			f.git("checkout", branch)
			f.git("branch", "-D", "release")
			f.success("add", "demo", f.url)
			local := filepath.Join(f.root, "demo")
			refs := f.git("-C", local, "for-each-ref")
			require.ErrorIs(t, f.checkout("demo", "", id[:7]), repo.ErrInvalidCommit)
			require.NoError(t, f.checkout("demo", "", id))
			require.Equal(t, "name: historical", f.chart("demo"))
			require.NoFileExists(t, filepath.Join(local, ".git", "objects", id[:2], id[2:]))
			require.Equal(t, refs, f.git("-C", local, "for-each-ref"))
		})
	}
}

func TestRepoCommitMissingTree(t *testing.T) {
	for _, mode := range []string{"commit", "tag", "latest", "main"} {
		t.Run(mode, func(t *testing.T) {
			f := newRepoFixture(t, "main")
			initial := f.commit("name: initial")
			f.success("add", "demo", f.url)
			id := f.commit("name: recovered")
			local := filepath.Join(f.root, "demo")
			object := filepath.Join(".git", "objects", id[:2], id[2:])
			require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(local, object)), 0755))
			data, err := os.ReadFile(filepath.Join(f.dir, object))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(local, object), data, 0644))

			version, commit := "latest", ""
			switch mode {
			case "commit":
				commit = id[:7]
			case "main":
				f.git("-C", local, "update-ref", "refs/remotes/origin/main", id)
				f.git("-C", local, "remote", "set-url", "origin", f.url+"/missing")
				require.ErrorContains(t, f.checkout("demo", version, commit), "cannot find commit "+id)
				require.Equal(t, initial, f.git("-C", local, "rev-parse", "HEAD"))
				require.Equal(t, "name: initial", f.chart("demo"))
				f.git("-C", local, "remote", "set-url", "origin", f.url)
			case "tag", "latest":
				f.git("tag", "v1")
				f.git("-C", local, "update-ref", "refs/tags/v1", id)
				if mode == "tag" {
					version = "v1"
				}
			}
			require.NoError(t, f.checkout("demo", version, commit))
			require.Equal(t, "name: recovered", f.chart("demo"))
		})
	}
}

func TestRepoVersions(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: one")
	f.git("tag", "v1")
	id := f.commit("name: middle")
	f.commit("name: two")
	f.git("tag", "-a", "v2", "-m", "two")
	f.commit("name: tip")
	require.Contains(t, f.success("add", "demo", f.url), "checked out v2")
	require.Equal(t, "name: two", f.chart("demo"))
	require.ErrorContains(t, f.checkout("demo", "V1", ""), "V1")
	require.Equal(t, "name: two", f.chart("demo"))
	require.ErrorContains(t, f.checkout("demo", "", id[:7]), "full")
	require.NoError(t, f.checkout("demo", "missing", id))
	require.Equal(t, "name: middle", f.chart("demo"))
	require.Contains(t, f.success("list"), id[:7])
	require.NoError(t, f.checkout("demo", "v1", ""))
	require.Contains(t, f.success("list"), "v1")
	require.NoError(t, f.checkout("demo", "", id[:7]))
	require.ErrorContains(t, f.checkout("demo", "", strings.Repeat("a", 40)), "commit")
	require.ErrorContains(t, f.checkout("demo", "v99.99.99", ""), "v99.99.99")
	require.Equal(t, "name: middle", f.chart("demo"))
	f.git("tag", "v3")
	require.NoError(t, f.checkout("demo", "v3", ""))
	require.Equal(t, "name: tip", f.chart("demo"))
	f.commit("name: four")
	f.git("tag", "v4")
	f.git("tag", "-d", "v1")
	out, err := f.run("update", "missing", "demo", "absent")
	require.ErrorContains(t, err, "missing, absent")
	require.Contains(t, out, "repo `demo` updated, latest tag: v4")
	require.Contains(t, f.success("list"), "v3")
	require.Equal(t, "name: tip", f.chart("demo"))
	require.NoError(t, f.checkout("demo", "latest", ""))
	require.Equal(t, "name: four", f.chart("demo"))
	require.NoError(t, f.checkout("demo", "v1", ""))
}

func TestRepoTemplate(t *testing.T) {
	f := newRepoFixture(t, "main")
	require.NoError(t, os.Mkdir(filepath.Join(f.dir, "templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates", "output.txt"), []byte("release {{ .TeaChart.Version }}"), 0644))
	f.git("add", "templates")
	id := f.commit("name: demo\nversion: 1.0.0\n")
	f.commit("name: demo\nversion: 2.0.0\n")
	f.git("tag", "release")
	f.success("add", "localdemo", f.url)
	render := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := NewTemplateCmd(t.Context(), f.global)
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"localdemo"}, args...))
		require.NoError(t, cmd.Execute())
		return out.String()
	}
	require.Contains(t, render("--version", "latest", "--commit", id), "release 1.0.0")
	require.Contains(t, render(), "release 2.0.0")
	f.git("reset", "--hard", id)
	f.git("tag", "-f", "release")
	f.success("update", "localdemo")
	require.Contains(t, f.chart("localdemo"), "2.0.0")
	require.Contains(t, render(), "release 1.0.0")
}
