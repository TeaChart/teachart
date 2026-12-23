// Copyright © 2026 TeaChart Authors

package cmd

import (
	"errors"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/repo"
)

func (f *repoFixture) version(name string) string {
	f.t.Helper()
	for _, line := range strings.Split(f.success("list"), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == name {
			return fields[2]
		}
	}
	require.Fail(f.t, "repo not listed", name)
	return ""
}

func (f *repoFixture) local(name string, args ...string) string {
	f.t.Helper()
	return f.git(append([]string{"-C", filepath.Join(f.root, name)}, args...)...)
}

func TestRepoDefaultBranch(t *testing.T) {
	for _, branch := range []string{"master", "develop", "release/1.0"} {
		t.Run(branch, func(t *testing.T) {
			f := newRepoFixture(t, branch)
			f.commit("name: first")
			require.Contains(t, f.success("add", "demo", f.url), "checked out "+branch)
			require.Equal(t, "name: first", f.chart("demo"))
			require.Equal(t, branch, f.version("demo"))
			f.commit("name: second")
			require.Contains(t, f.success("update", "demo"), "latest tag: none")
			require.NoError(t, f.checkout("demo", "", ""))
			require.Equal(t, "name: second", f.chart("demo"))
			require.Equal(t, branch, f.version("demo"))
			require.Equal(t, "refs/remotes/origin/"+branch, f.local("demo", "symbolic-ref", "refs/remotes/origin/HEAD"))
			require.Empty(t, f.local("demo", "for-each-ref", "refs/teachart"))
		})
	}
}

func TestRepoDefaultBranchChange(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: on-main")
	f.success("add", "demo", f.url)
	f.git("checkout", "-b", "develop")
	f.commit("name: on-develop")
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: on-main", f.chart("demo"))
	f.success("update", "demo")
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: on-develop", f.chart("demo"))
	require.Equal(t, "develop", f.version("demo"))
}

func TestRepoDefaultBranchPrefersLatestTag(t *testing.T) {
	f := newRepoFixture(t, "master")
	f.commit("name: tagged")
	f.git("tag", "v1")
	f.commit("name: tip")
	require.Contains(t, f.success("add", "demo", f.url), "checked out v1")
	require.Equal(t, "name: tagged", f.chart("demo"))
	f.success("update", "demo")
	require.NoError(t, f.checkout("demo", "latest", ""))
	require.Equal(t, "name: tagged", f.chart("demo"))
	require.Equal(t, "v1", f.version("demo"))
}

func TestRepoWithoutDefaultBranchRecord(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: on-main")
	f.success("add", "demo", f.url)
	f.local("demo", "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	f.git("checkout", "-b", "develop")
	f.commit("name: on-develop")
	f.local("demo", "remote", "set-url", "origin", f.url+"/missing")
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: on-main", f.chart("demo"))
	require.Equal(t, "main", f.version("demo"))
	f.local("demo", "remote", "set-url", "origin", f.url)
	f.success("update", "demo")
	require.NoError(t, f.checkout("demo", "", ""))
	require.Equal(t, "name: on-develop", f.chart("demo"))
}

func TestRepoDefaultBranchMessages(t *testing.T) {
	f := newRepoFixture(t, "master")
	help := f.success("update", "--help")
	require.Contains(t, help, "default branch")
	require.NotContains(t, help, "main")
	f.commit("name: demo")
	f.git("symbolic-ref", "HEAD", "refs/heads/absent")
	_, err := f.run("add", "demo", f.url)
	require.ErrorIs(t, err, repo.ErrNoVersion)
	require.ErrorContains(t, err, "default branch")
	require.NotContains(t, err.Error(), "main")
}

func TestRepoMissingTagIgnoresDefaultBranch(t *testing.T) {
	f := newRepoFixture(t, "master")
	f.commit("name: first")
	f.success("add", "demo", f.url)
	f.commit("name: second")
	for _, version := range []string{"v9", "master"} {
		require.ErrorContains(t, f.checkout("demo", version, ""), `fetch tag "`+version+`": tag not found`)
		require.Equal(t, "name: first", f.chart("demo"))
	}
}

func TestRepoUndeclaredDefaultBranch(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: on-main")
	f.git("symbolic-ref", "HEAD", "refs/heads/absent")
	f.success("add", "with-main", f.url)
	require.Equal(t, "name: on-main", f.chart("with-main"))
	require.Equal(t, "main", f.version("with-main"))

	f.git("branch", "-m", "main", "other")
	f.git("tag", "v1", "other")
	f.success("add", "with-tag", f.url)
	require.Equal(t, "v1", f.version("with-tag"))
	f.success("update", "with-main")
	require.Empty(t, f.local("with-main", "for-each-ref", "refs/remotes/origin/HEAD"))
	require.NoError(t, f.checkout("with-main", "", ""))
	require.Equal(t, "v1", f.version("with-main"))
}

func TestRepoEmptyRemote(t *testing.T) {
	f := newRepoFixture(t, "main")
	_, err := f.run("add", "demo", f.url)
	require.ErrorIs(t, err, repo.ErrNoVersion)
	entries, err := os.ReadDir(f.root)
	if !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
	require.Empty(t, entries)
}

func TestRepoDefaultBranchPathConflict(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"nested", "release", "release/1.0"},
		{"parent", "release/1.0", "release"},
	} {
		for _, packed := range []bool{false, true} {
			name := tc.name + "/loose"
			if packed {
				name = tc.name + "/packed"
			}
			t.Run(name, func(t *testing.T) {
				f := newRepoFixture(t, tc.from)
				f.commit("name: old")
				f.success("add", "demo", f.url)
				if packed {
					f.local("demo", "pack-refs", "--all")
				}
				root := filepath.Join(f.root, "demo", ".git", "refs")
				if tc.from == "release/1.0" {
					for _, dir := range []string{"heads", "remotes/origin"} {
						require.NoError(t, os.MkdirAll(filepath.Join(root, dir, "release", "left", "over"), 0755))
					}
				}
				f.git("branch", "-m", tc.from, "moving")
				f.git("branch", "-m", "moving", tc.to)
				f.commit("name: new")
				f.success("update", "demo")
				require.Equal(t, "name: old", f.chart("demo"))
				require.Equal(t, tc.from, f.version("demo"))
				require.NoError(t, f.checkout("demo", "", ""))
				require.Equal(t, "name: new", f.chart("demo"))
				require.Equal(t, tc.to, f.version("demo"))
				require.Equal(t, "refs/heads/"+tc.to+"\nrefs/remotes/origin/HEAD\nrefs/remotes/origin/"+tc.to,
					f.local("demo", "for-each-ref", "--format=%(refname)"))
			})
		}
	}
}

func (f *repoFixture) detachHead() {
	f.t.Helper()
	f.git("checkout", "--detach")
	f.commit("name: detached")
}

func (f *repoFixture) serveHTTP() {
	f.t.Helper()
	git, err := exec.LookPath("git")
	require.NoError(f.t, err)
	server := httptest.NewServer(&cgi.Handler{
		Path: git,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + f.dir, "GIT_HTTP_EXPORT_ALL=1"},
	})
	f.t.Cleanup(server.Close)
	f.url = server.URL + "/.git"
}

func TestRepoDetachedHead(t *testing.T) {
	for _, scheme := range []string{"file", "http"} {
		t.Run(scheme, func(t *testing.T) {
			f := newRepoFixture(t, "main")
			if scheme == "http" {
				f.serveHTTP()
			}
			f.commit("name: first")
			f.detachHead()
			require.Contains(t, f.success("add", "demo", f.url), "checked out main")
			require.Equal(t, "name: first", f.chart("demo"))
			require.Equal(t, "main", f.version("demo"))

			f.git("checkout", "main")
			second := f.commit("name: second")
			f.detachHead()
			f.success("update", "demo")
			require.NoError(t, f.checkout("demo", "", ""))
			require.Equal(t, "name: second", f.chart("demo"))
			require.Equal(t, "main", f.version("demo"))

			f.git("tag", "v1", second)
			f.success("add", "tagged", f.url)
			require.Equal(t, "v1", f.version("tagged"))
		})
	}
}

func TestRepoDetachedHeadExplicitVersion(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: first")
	f.success("add", "demo", f.url)
	f.commit("name: tagged")
	f.git("tag", "v1")
	direct := f.commit("name: direct")
	history := f.commit("name: history")
	f.commit("name: tip")
	f.detachHead()

	for _, tc := range []struct{ name, version, commit, shaWants string }{
		{"tagged", "v1", "", "true"},
		{"direct", "", direct, "true"},
		{"history", "", history, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.git("config", "uploadpack.allowReachableSHA1InWant", tc.shaWants)
			require.NoError(t, f.checkout("demo", tc.version, tc.commit))
			require.Equal(t, "name: "+tc.name, f.chart("demo"))
		})
	}
}

func TestRepoDetachedHeadWithoutMain(t *testing.T) {
	f := newRepoFixture(t, "other")
	f.commit("name: tagged")
	f.detachHead()
	requireNoVersion := func() {
		t.Helper()
		_, err := f.run("add", "demo", f.url)
		require.ErrorIs(t, err, repo.ErrNoVersion)
		require.ErrorContains(t, err, "default branch or tag not found")
		leftovers, err := filepath.Glob(filepath.Join(f.root, "*"))
		require.NoError(t, err)
		require.Empty(t, leftovers)
	}
	requireNoVersion()

	f.git("tag", "v1", "other")
	require.Contains(t, f.success("add", "demo", f.url), "checked out v1")
	require.Equal(t, "name: tagged", f.chart("demo"))
	require.Equal(t, "v1", f.version("demo"))

	f.success("remove", "demo")
	f.git("tag", "-d", "v1")
	f.git("branch", "-D", "other")
	requireNoVersion()
}

func TestRepoDetachedHeadOnBranch(t *testing.T) {
	f := newRepoFixture(t, "main")
	f.commit("name: on-main")
	f.git("checkout", "-b", "develop")
	f.commit("name: on-develop")
	f.git("checkout", "--detach")
	f.success("add", "demo", f.url)
	require.Equal(t, "develop", f.version("demo"))
	require.Equal(t, "name: on-develop", f.chart("demo"))
}

func TestGitDependencyDetachedHead(t *testing.T) {
	f := newRepoFixture(t, "main")
	parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
	t.Chdir(t.TempDir())
	addCommit := func(service string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "templates"), 0755))
		data := "services:\n  " + service + ":\n    image: busybox\n"
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "templates", "sub.yaml"), []byte(data), 0644))
		f.git("add", "templates")
		f.commit("name: sub\nversion: 0.1.0\n")
	}
	requireService := func(version, service string) {
		t.Helper()
		writeDependency(t, parent, "git+"+f.url, version)
		out, _, err := runTeachart(t, "template", "--dir", parent)
		require.NoError(t, err)
		require.Contains(t, out, service+":")
	}
	addCommit("first")
	f.git("checkout", "--detach")
	addCommit("detached")
	requireService("", "first")
	requireService("latest", "first")

	f.git("checkout", "main")
	addCommit("second")
	f.git("tag", "v1")
	addCommit("third")
	f.git("checkout", "--detach")
	addCommit("detached")
	requireService("v1", "second")
	requireService("", "second")
	f.git("tag", "-d", "v1")
	requireService("", "third")
}
