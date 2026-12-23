// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

func (f *repoFixture) addLegacy(name string) string {
	f.t.Helper()
	_, err := repo.NewManager(f.legacy, "").Add(f.t.Context(), name, f.url, repo.AddOptions{})
	require.NoError(f.t, err)
	return filepath.Join(f.legacy, name)
}

func (f *repoFixture) runSplit(args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	cmd := NewRepoCmd(f.t.Context(), f.global)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func readChart(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "Chart.yaml"))
	require.NoError(t, err)
	return string(data)
}

func snapshotRepos(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(path)
		}
		files[path] = info.Mode().String() + "\n" + string(data)
		return err
	}))
	return files
}

func requirePermissions(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires file permissions that apply to the current user")
	}
}

func makeReadOnly(t *testing.T, dir string) {
	t.Helper()
	modes := make(map[string]fs.FileMode)
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		modes[path] = info.Mode().Perm()
		return err
	}))
	for path, mode := range modes {
		require.NoError(t, os.Chmod(path, mode&^0222))
	}
	t.Cleanup(func() {
		for path, mode := range modes {
			_ = os.Chmod(path, mode)
		}
	})
}

func TestLegacyRepo(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: before")
	path := f.addLegacy("demo")
	out, errOut, err := f.runSplit("list")
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Equal(t, []string{"NAME", "URL", "VERSION", "demo", f.url, "main"}, strings.Fields(out))

	id := f.commit("name: after\nversion: 1.0.0\n")
	f.git("tag", "v2")
	for _, args := range [][]string{{"update"}, {"update", "demo"}} {
		out, errOut, err = f.runSplit(args...)
		require.NoError(t, err)
		require.Empty(t, errOut)
		require.Equal(t, "repo `demo` updated, latest tag: v2\n", out)
	}
	opts := newInstallOptions(f.global)
	opts.helm.chartType = "teachart"
	chart, err := resolveChart(t.Context(), f.global, opts.ChartOptions, opts.helm, []string{"demo"}, "", "checkout failed")
	require.NoError(t, err)
	require.Equal(t, path, chart.path)
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	require.Equal(t, id, location.ResolvedCommit)
	require.Contains(t, readChart(t, path), "name: after")

	out, errOut, err = f.runSplit("remove", "demo")
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Equal(t, "repo demo removed\n", out)
	require.NoDirExists(t, path)
	require.DirExists(t, f.legacy)
	require.NoDirExists(t, f.root)
}

func TestLegacyRepoDependencyOrigin(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	path := f.addLegacy("demo")
	chart := &options.ChartOptions{UserName: "user", Password: "dummy"}
	got, source, err := checkoutGitChart(t.Context(), f.global, chart, "demo", "checkout failed")
	require.NoError(t, err)
	require.Equal(t, path, got)
	require.Equal(t, f.url, source.Origin)
}

func TestLegacyRepoAddConflict(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: legacy")
	path := f.addLegacy("demo")
	before := snapshotRepos(t, f.legacy)
	for _, url := range []string{f.url, f.url + "/missing"} {
		_, err := f.run("add", "demo", url)
		require.EqualError(t, err, "repo `demo` already exists in the legacy location "+path+
			". use --force/-f to add it to the new location and keep the legacy repo")
	}
	require.Equal(t, before, snapshotRepos(t, f.legacy))
	require.NoDirExists(t, f.root)
}

func TestLegacyRepoForceAdd(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: legacy")
	path := f.addLegacy("demo")
	before := snapshotRepos(t, f.legacy)
	f.commit("name: new")
	out, errOut, err := f.runSplit("add", "demo", f.url, "--force")
	require.NoError(t, err)
	require.Contains(t, out, "repo `demo` added, checked out main")
	require.NotContains(t, out, path)
	require.Equal(t, "legacy repo "+path+" is kept but no longer used\n", errOut)
	require.Equal(t, "name: new", f.chart("demo"))

	f.commit("name: newer")
	f.success("update", "demo")
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: newer", f.chart("demo"))
	require.Equal(t, before, snapshotRepos(t, f.legacy))
	_, err = f.run("add", "demo", f.url)
	require.EqualError(t, err, "repo `demo` already exists. use --force/-f to overwrite the repo.")
}

func TestLegacyRepoSameName(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: legacy")
	path := f.addLegacy("demo")
	f.success("add", "demo", f.url, "--force")
	f.success("add", "other", f.url)
	before := snapshotRepos(t, f.legacy)
	id := f.commit("name: updated")
	warning := "WARNING: legacy repo " + path + " is not used, a repo with the same name exists in the new location\n"

	out, errOut, err := f.runSplit("list")
	require.NoError(t, err)
	require.Equal(t, []string{"NAME", "URL", "VERSION", "demo", f.url, "main", "other", f.url, "main"}, strings.Fields(out))
	require.Equal(t, warning, errOut)

	for _, args := range [][]string{{"update"}, {"update", "demo", "demo"}} {
		out, errOut, err = f.runSplit(args...)
		require.NoError(t, err)
		require.NotContains(t, out, path)
		require.Equal(t, warning, errOut)
	}
	_, errOut, err = f.runSplit("update", "other")
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Equal(t, id, f.git("-C", filepath.Join(f.root, "demo"), "rev-parse", "refs/remotes/origin/main"))
	require.Equal(t, before, snapshotRepos(t, f.legacy))
}

func TestLegacyRepoRemove(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	path := f.addLegacy("demo")
	f.success("add", "demo", f.url, "--force")
	siblings := []string{".tmp-demo-123", ".old-.tmp-demo-123"}
	for _, name := range siblings {
		require.NoError(t, os.MkdirAll(filepath.Join(f.legacy, name, "repo"), 0755))
	}
	before := snapshotRepos(t, f.legacy)

	out, errOut, err := f.runSplit("remove", "demo")
	require.NoError(t, err)
	require.Equal(t, "repo demo removed\n", out)
	require.Equal(t, "legacy repo "+path+" is active again\n", errOut)
	require.NoDirExists(t, filepath.Join(f.root, "demo"))
	require.Equal(t, before, snapshotRepos(t, f.legacy))

	out, errOut, err = f.runSplit("remove", "demo")
	require.NoError(t, err)
	require.Equal(t, "repo demo removed\n", out)
	require.Empty(t, errOut)
	require.NoDirExists(t, path)
	for _, name := range siblings {
		require.DirExists(t, filepath.Join(f.legacy, name, "repo"))
	}
	_, err = f.run("remove", "demo")
	require.EqualError(t, err, "repo `demo` does not exist in "+f.root)
}

func TestLegacyRepoSameDirectory(t *testing.T) {
	check := func(t *testing.T, f *repoFixture) {
		t.Helper()
		f.commit("name: first")
		f.success("add", "demo", f.url)
		out, errOut, err := f.runSplit("list")
		require.NoError(t, err)
		require.Empty(t, errOut)
		require.Equal(t, []string{"NAME", "URL", "VERSION", "demo", f.url, "main"}, strings.Fields(out))
		_, err = f.run("add", "demo", f.url)
		require.EqualError(t, err, "repo `demo` already exists. use --force/-f to overwrite the repo.")
		f.commit("name: second")
		_, errOut, err = f.runSplit("add", "demo", f.url, "--force")
		require.NoError(t, err)
		require.Empty(t, errOut)
		require.Equal(t, "name: second", f.chart("demo"))
		_, errOut, err = f.runSplit("remove", "demo")
		require.NoError(t, err)
		require.Empty(t, errOut)
		require.NoDirExists(t, filepath.Join(f.root, "demo"))
	}
	t.Run("path", func(t *testing.T) {
		if runtime.GOOS == "darwin" {
			t.Skip("the user directory has a fixed path below HOME")
		}
		f := newRepoFixture(t, "main")
		install := filepath.Dir(f.legacy)
		t.Setenv("XDG_DATA_HOME", install)
		t.Setenv("LOCALAPPDATA", install)
		f.global = options.NewGlobalOptions(filepath.Join(filepath.Base(install), "teachart", "repos"))
		f.legacy = f.global.LegacyRepoRootDir()
		f.root = f.legacy
		check(t, f)
	})
	t.Run("link", func(t *testing.T) {
		f := newRepoFixture(t, "main")
		require.NoError(t, os.MkdirAll(f.root, 0700))
		if err := os.Symlink(f.root, f.legacy); err != nil {
			t.Skipf("cannot create symlinks: %v", err)
		}
		check(t, f)
	})
}

func TestLegacyRepoLocationMissing(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	for _, args := range [][]string{{"list"}, {"add", "demo", f.url}, {"list"}, {"update"}, {"remove", "demo"}} {
		_, errOut, err := f.runSplit(args...)
		require.NoError(t, err)
		require.Empty(t, errOut, "%v", args)
	}
	require.NoDirExists(t, f.legacy)
}

func TestLegacyRepoLocationUnreadable(t *testing.T) {
	requirePermissions(t)
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	f.addLegacy("old")
	t.Cleanup(func() { _ = os.Chmod(f.legacy, 0755) })
	for _, mode := range []fs.FileMode{0, 0600} {
		require.NoError(t, os.Chmod(f.legacy, mode))
		for _, args := range [][]string{{"add", "demo", f.url}, {"list"}, {"update"}, {"update", "demo"}} {
			out, errOut, err := f.runSplit(args...)
			require.NoError(t, err)
			require.Contains(t, out, "demo")
			require.NotContains(t, out, "old")
			require.Contains(t, errOut, "WARNING: cannot read the legacy repo directory: ")
			require.Contains(t, errOut, f.legacy)
		}
		require.NoError(t, f.checkout("demo", "", ""))
		err := f.checkout("old", "", "")
		require.ErrorContains(t, err, "repo `old` does not exist")
		require.ErrorContains(t, err, "cannot read the legacy repo directory")
		_, err = f.run("remove", "old")
		require.ErrorContains(t, err, "repo `old` does not exist")
		require.ErrorContains(t, err, "cannot read the legacy repo directory")
		out, err := f.run("update", "old")
		require.EqualError(t, err, "failed to update repos: old")
		require.Contains(t, out, "repo does not exist: old (cannot read the legacy repo directory")
		f.success("remove", "demo")
	}
}

func TestLegacyRepoNotWritable(t *testing.T) {
	requirePermissions(t)
	f := newRepoFixture(t, "main")
	f.commit("name: before")
	path := f.addLegacy("a")
	partial := f.addLegacy("b")
	f.success("add", "z", f.url)
	makeReadOnly(t, path)
	makeReadOnly(t, filepath.Join(partial, ".git", "refs"))
	before := snapshotRepos(t, f.legacy)
	id := f.commit("name: after")

	out, errOut, err := f.runSplit("update")
	require.EqualError(t, err, "failed to update repos: a, b")
	require.Equal(t, "repo `z` updated, latest tag: none\n", out)
	require.Equal(t, id, f.git("-C", filepath.Join(f.root, "z"), "rev-parse", "refs/remotes/origin/main"))
	for _, name := range []string{"a", "b"} {
		hint := "use `repo add " + name + " URL --force` to add the repo to your own directory"
		require.Contains(t, errOut, "repo `"+name+"` update failed: legacy repo "+filepath.Join(f.legacy, name)+" is not writable")
		require.Contains(t, errOut, hint)
		err = f.checkout(name, "", "")
		require.ErrorContains(t, err, hint)
		require.ErrorIs(t, err, os.ErrPermission)
	}
	require.Equal(t, before, snapshotRepos(t, f.legacy))

	f.success("add", "a", f.url, "--force")
	require.NoError(t, f.checkout("a", "", ""))
	require.Equal(t, "name: after", f.chart("a"))
}

func TestLegacyRepoReadOnlyWorktreeDirectory(t *testing.T) {
	requirePermissions(t)
	f := newRepoFixture(t, "main")
	f.commit("name: before")
	path := f.addLegacy("demo")
	ignored := filepath.Join(path, "ignored")
	require.NoError(t, os.Mkdir(ignored, 0755))
	makeReadOnly(t, ignored)
	id := f.commit("name: after")
	_, errOut, err := f.runSplit("update", "demo")
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Equal(t, id, f.git("-C", path, "rev-parse", "refs/remotes/origin/main"))
	require.ErrorContains(t, f.checkout("demo", "", ""), "`repo add demo URL --force`")
	require.Equal(t, "name: before", readChart(t, path))
}

func TestLegacyRepoInterruptedReplacement(t *testing.T) {
	setup := func(t *testing.T) (f *repoFixture, path, backup string) {
		t.Helper()
		f = newRepoFixture(t, "main")
		f.commit("name: legacy")
		path = f.addLegacy("demo")
		f.commit("name: new")
		f.success("add", "demo", f.url, "--force")
		backup = filepath.Join(f.root, ".old-.tmp-demo-123")
		require.NoError(t, os.Mkdir(backup, 0700))
		require.NoError(t, os.Rename(filepath.Join(f.root, "demo"), filepath.Join(backup, "repo")))
		return f, path, backup
	}
	t.Run("read", func(t *testing.T) {
		f, path, _ := setup(t)
		legacy, current := snapshotRepos(t, f.legacy), snapshotRepos(t, f.root)
		out, errOut, err := f.runSplit("list")
		require.NoError(t, err)
		require.Equal(t, noRepositories+"\n", out)
		require.Contains(t, errOut, "WARNING: legacy repo "+path+" is not used")
		for _, args := range [][]string{{"update"}, {"update", "demo"}} {
			_, errOut, err = f.runSplit(args...)
			require.EqualError(t, err, "failed to update repos: demo")
			require.Contains(t, errOut, "can be restored with `repo add demo URL`")
		}
		require.ErrorContains(t, f.checkout("demo", "", ""), "use `repo add`")
		require.Equal(t, legacy, snapshotRepos(t, f.legacy))
		require.Equal(t, current, snapshotRepos(t, f.root))
	})
	t.Run("add", func(t *testing.T) {
		f, _, backup := setup(t)
		legacy := snapshotRepos(t, f.legacy)
		_, err := f.run("add", "demo", f.url)
		require.EqualError(t, err, "repo `demo` already exists. use --force/-f to overwrite the repo.")
		require.Equal(t, "name: new", f.chart("demo"))
		require.NoDirExists(t, backup)
		require.NoError(t, f.checkout("demo", "", ""))
		require.Equal(t, legacy, snapshotRepos(t, f.legacy))
	})
	t.Run("failed force add", func(t *testing.T) {
		f, _, _ := setup(t)
		legacy := snapshotRepos(t, f.legacy)
		_, err := f.run("add", "demo", f.url+"/missing", "--force")
		require.Error(t, err)
		require.Equal(t, "name: new", f.chart("demo"))
		require.Equal(t, legacy, snapshotRepos(t, f.legacy))
	})
	t.Run("remove", func(t *testing.T) {
		f, path, backup := setup(t)
		legacy := snapshotRepos(t, f.legacy)
		out, errOut, err := f.runSplit("remove", "demo")
		require.NoError(t, err)
		require.Equal(t, "repo demo removed\n", out)
		require.Equal(t, "legacy repo "+path+" is active again\n", errOut)
		require.NoDirExists(t, backup)
		require.Equal(t, legacy, snapshotRepos(t, f.legacy))
		require.NoError(t, f.checkout("demo", "", ""))
		f.success("remove", "demo")
		require.NoDirExists(t, path)
	})
	t.Run("running", func(t *testing.T) {
		f, _, backup := setup(t)
		require.NoError(t, os.MkdirAll(filepath.Join(f.root, ".old-.tmp-demo-0", "repo"), 0700))
		require.NoError(t, os.WriteFile(filepath.Join(backup, ".teachart-owner"), []byte(strconv.Itoa(os.Getpid())), 0600))
		legacy, current := snapshotRepos(t, f.legacy), snapshotRepos(t, f.root)
		for _, args := range [][]string{{"add", "demo", f.url}, {"remove", "demo"}} {
			_, err := f.run(args...)
			require.ErrorContains(t, err, "is being replaced")
		}
		require.Equal(t, legacy, snapshotRepos(t, f.legacy))
		require.Equal(t, current, snapshotRepos(t, f.root))
	})
}

func TestLegacyRepoRemoteErrorHasNoHint(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	path := f.addLegacy("demo")
	f.git("-C", path, "remote", "set-url", "origin", f.url+"/missing")
	out, err := f.run("update", "demo")
	require.EqualError(t, err, "failed to update repos: demo")
	require.NotContains(t, out, "--force")
}

func TestLegacyRepoNameCase(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: legacy")
	path := f.addLegacy("Demo")
	if _, err := os.Stat(filepath.Join(f.legacy, "dEMO")); err == nil {
		t.Skip("requires a case-sensitive file system")
	}
	f.commit("name: new")
	_, errOut, err := f.runSplit("add", "demo", f.url)
	require.NoError(t, err)
	require.Empty(t, errOut)
	out, errOut, err := f.runSplit("list")
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Equal(t, []string{"NAME", "URL", "VERSION", "Demo", f.url, "main", "demo", f.url, "main"}, strings.Fields(out))
	require.NoError(t, f.checkout("Demo", "", ""))
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: legacy", readChart(t, path))
	require.Equal(t, "name: new", f.chart("demo"))
}

func TestLegacyRepoFailedForceAdd(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: legacy")
	f.addLegacy("both")
	f.addLegacy("old")
	f.success("add", "both", f.url, "--force")
	legacy, current := snapshotRepos(t, f.legacy), snapshotRepos(t, f.root)
	f.git("rm", "Chart.yaml")
	f.commit("")
	for _, name := range []string{"both", "old"} {
		_, err := f.run("add", name, f.url+"/missing", "--force")
		require.Error(t, err)
		_, err = f.run("add", name, f.url, "--force")
		require.ErrorIs(t, err, repo.ErrNotChart)
	}
	require.Equal(t, legacy, snapshotRepos(t, f.legacy))
	require.Equal(t, current, snapshotRepos(t, f.root))
}

func TestLegacyRepoKeepsBackups(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	path := f.addLegacy("demo")
	backup := filepath.Join(f.legacy, ".old-.tmp-demo-123")
	require.NoError(t, os.Mkdir(backup, 0755))
	require.NoError(t, os.Rename(path, filepath.Join(backup, "repo")))
	before := snapshotRepos(t, f.legacy)
	f.success("add", "demo", f.url)
	f.success("add", "demo", f.url, "--force")
	f.success("list")
	f.success("update")
	f.success("remove", "demo")
	require.Equal(t, before, snapshotRepos(t, f.legacy))
}

func TestRepoDirectoryCreation(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	for _, args := range [][]string{{"list"}, {"update"}, {"--help"}} {
		f.success(args...)
	}
	_, err := f.run("update", "missing")
	require.Error(t, err)
	_, err = f.run("remove", "missing")
	require.Error(t, err)
	require.Error(t, f.checkout("missing", "", ""))
	require.NoDirExists(t, filepath.Dir(f.root))

	f.success("add", "demo", f.url)
	require.DirExists(t, filepath.Join(f.root, "demo"))
	require.NoDirExists(t, f.legacy)
	if runtime.GOOS != "windows" {
		for _, dir := range []string{f.root, filepath.Dir(f.root)} {
			info, err := os.Stat(dir)
			require.NoError(t, err)
			require.Equal(t, fs.FileMode(0700), info.Mode().Perm())
		}
	}
}

func TestGitDependencyCache(t *testing.T) {
	f := newRepoFixture(t, "main")
	require.NoError(t, os.Mkdir(filepath.Join(f.dir, "templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates", "sub.yaml"), []byte("services:\n  sub:\n    image: busybox\n"), 0644))
	f.git("add", "templates")
	f.commit("name: sub\nversion: 0.1.0\n")
	f.git("tag", "v1")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	writeDependency(t, parent, "git+"+f.url, "v1")
	t.Chdir(t.TempDir())
	cache, err := f.global.DependencyCacheDir()
	require.NoError(t, err)
	require.NoDirExists(t, cache)
	out, _, err := runTeachart(t, "template", "--dir", parent)
	require.NoError(t, err)
	require.Contains(t, out, "sub:")
	entries, err := os.ReadDir(cache)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(cache)
		require.NoError(t, err)
		require.Equal(t, fs.FileMode(0700), info.Mode().Perm())
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Join(filepath.Dir(exe), "deps"))
	require.NoDirExists(t, f.root)

	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(key, "")
	}
	_, _, err = runTeachart(t, "template", "--dir", parent)
	require.ErrorContains(t, err, "cannot determine the user directory")
}

func TestNoUserDirectory(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: demo")
	t.Chdir(t.TempDir())
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, "")
	}
	for _, args := range [][]string{{"add", "demo", f.url}, {"list"}, {"update"}, {"remove", "demo"}} {
		_, err := f.run(args...)
		require.ErrorContains(t, err, "cannot determine the user directory", "%v", args)
	}
	require.ErrorContains(t, f.checkout("demo", "", ""), "cannot determine the user directory")
	_, _, err := runTeachart(t, "version")
	require.NoError(t, err)
	chart := newLintChart(t, "compose.yaml", "services:\n  web:\n    image: nginx\n")
	out, _, err := runTeachart(t, "template", "--dir", chart)
	require.NoError(t, err)
	require.Contains(t, out, "web:")
}

func TestLegacyRepoRevisions(t *testing.T) {
	f := newRepoFixture(t, "main")
	require.NoError(t, os.Mkdir(filepath.Join(f.dir, "templates"), 0755))
	commit := func(image string) string {
		t.Helper()
		data := "services:\n  web:\n    image: " + image + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates", "compose.yaml"), []byte(data), 0644))
		f.git("add", "templates")
		return f.commit("name: demo\nversion: 0.1.0\n")
	}
	first := commit("first")
	path := f.addLegacy("demo")
	p := newTestProject(t)
	f.global.ProjectDir, f.global.ProjectName, f.global.TempDirName = p.global.ProjectDir, p.global.ProjectName, p.global.TempDirName
	p.global = f.global
	requireImage := func(image string) {
		t.Helper()
		data, err := os.ReadFile(p.path("compose.yaml"))
		require.NoError(t, err)
		require.Contains(t, string(data), "image: "+image)
	}

	p.mustRun(newInstallCmd, "demo")
	require.Equal(t, first, p.record().Chart.ResolvedCommit)
	second := commit("second")
	f.success("update", "demo")
	p.mustRun(newUpgradeCmd)
	require.Equal(t, second, p.record().Chart.ResolvedCommit)
	requireImage("second")
	require.NoDirExists(t, f.root)

	third := commit("third")
	f.success("add", "demo", f.url, "--force")
	legacy := snapshotRepos(t, f.legacy)
	p.mustRun(newUpgradeCmd)
	require.Equal(t, third, p.record().Chart.ResolvedCommit)
	require.Equal(t, legacy, snapshotRepos(t, f.legacy))

	f.success("remove", "demo")
	f.success("remove", "demo")
	require.NoDirExists(t, path)
	p.mustRun(newRollbackCmd, "1")
	requireImage("first")
	require.Equal(t, first, p.record().Chart.ResolvedCommit)
}

func TestRevisionsWithoutUserDirectory(t *testing.T) {
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, "")
	}
	p := newTestProject(t).installed(teaTestChart(t), "one")
	p.upgrade("two")
	p.mustRun(newRollbackCmd)
	p.requireMessage("one")
	out, err := p.root("history")
	require.NoError(t, err)
	require.Contains(t, out, "Rollback to 1")
}
