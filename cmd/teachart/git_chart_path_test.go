// Copyright © 2026 TeaChart Authors

package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/repo"
)

// commitIn commits a chart in dir with a single service, and tags it unless tag is empty.
func (f *repoFixture) commitIn(dir, metadata, service, tag string) string {
	f.t.Helper()
	path := filepath.Join(f.dir, filepath.FromSlash(dir))
	addChartFile(f.t, path, "Chart.yaml", metadata)
	addChartFile(f.t, path, "templates/compose.yaml", "services:\n  "+service+":\n    image: busybox\n")
	f.git("add", ".")
	commit := f.commit("")
	if tag != "" {
		f.git("tag", tag)
	}
	return commit
}

func metadataOf(name, version string) string {
	return "name: " + name + "\nversion: " + version + "\n"
}

// newChartsRepo adds a repo named demo with the charts web and db, and a dependency inside web.
func newChartsRepo(t *testing.T) *repoFixture {
	t.Helper()
	f := newRepoFixture(t, "main")
	f.commitIn("charts/web/charts/lib", metadataOf("lib", "0.1.0"), "lib", "")
	f.commitIn("charts/web", metadataOf("web", "1.0.0"), "web-one", "web-1.0.0")
	f.commitIn("charts/db", metadataOf("db", "2.0.0"), "db-two", "db-2.0.0")
	f.commitIn("charts/web", metadataOf("web", "1.1.0"), "web-two", "web-1.1.0")
	f.success("add", "demo", f.url)
	return f
}

func TestGitChartPathRelease(t *testing.T) {
	const ref = "demo//charts/web"
	for kind, chart := range map[string]struct {
		create func(*testing.T) string
		header string
	}{
		"teachart": {teaTestChart, ""},
		"helm":     {helmTestChart, "apiVersion: v2\n"},
	} {
		t.Run(kind, func(t *testing.T) {
			f := newRepoFixture(t, "main")
			require.NoError(t, os.CopyFS(filepath.Join(f.dir, "charts/web"), os.DirFS(chart.create(t))))
			publish := func(version string) string {
				t.Helper()
				addChartFile(t, filepath.Join(f.dir, "charts/web"), "Chart.yaml", chart.header+demoMetadata(version))
				f.git("add", ".")
				commit := f.commit("")
				f.git("tag", "web-"+version)
				return commit
			}
			first := publish("0.1.0")
			f.success("add", "demo", f.url)
			p := newTestProject(t)
			t.Chdir(p.global.ProjectDir)
			p.mustRun(newInstallCmd, ref+"/", "--set", "message=v1")
			want := p.record().Chart
			require.Equal(t, ref, want.Ref)
			require.Equal(t, "git", want.Source)
			require.Equal(t, kind, want.DetectedType)
			require.Equal(t, first, want.ResolvedCommit)
			require.Contains(t, releaseStatus(p.record()), "Source: "+ref+"\n")

			addChartFile(t, ref, "Chart.yaml", metadataOf("same-named", "9.9.9"))
			addChartFile(t, ref, "templates/compose.yaml", "services: {same-named: {image: busybox}}\n")
			second := publish("0.2.0")
			f.success("update", "demo")
			stdout, _ := p.preview("--set", "message=v2")
			assert.Contains(t, stdout, "Comparing revision 1 (demo 0.1.0) with demo 0.2.0\n")
			assert.NotContains(t, stdout, "same-named")

			for _, step := range []struct {
				version, commit string
				args            []string
			}{{"0.2.0", second, nil}, {"0.1.0", first, []string{"--version", "0.1.0"}}, {"0.2.0", second, []string{"--commit", second}}} {
				p.mustRun(newUpgradeCmd, append(step.args, "--set", "message=v2")...)
				got := p.record().Chart
				require.Equal(t, ref, got.Ref)
				require.Equal(t, "git", got.Source)
				require.Equal(t, step.version, got.ChartVersion)
				require.Equal(t, step.commit, got.ResolvedCommit)
				require.NotContains(t, fmt.Sprint(p.generated()), "same-named")
			}

			local := newTestProject(t)
			local.mustRun(newInstallCmd, ref)
			require.Equal(t, "local", local.record().Chart.Source)
			require.Equal(t, "same-named", local.record().Chart.Name)
		})
	}

	t.Run("commands", func(t *testing.T) {
		newChartsRepo(t)
		t.Chdir(t.TempDir())
		out, err := executeRoot(t, "show", "chart", "demo//charts/db")
		require.NoError(t, err)
		require.Equal(t, metadataOf("db", "2.0.0"), out)
		out, err = executeRoot(t, "template", "demo//charts/web", "--version", "1.0.0")
		require.NoError(t, err)
		require.Contains(t, out, "web-one:")
		_, _, err = runTeachart(t, "convert", "demo//charts/web", "-o", "converted")
		require.NoError(t, err)
		_, err = executeRoot(t, "show", "chart", "demo//charts/web", "--version", "9.9.9")
		require.ErrorContains(t, err, `"9.9.9"`)
		_, err = executeRoot(t, "show", "chart", "demo//charts/none")
		require.ErrorIs(t, err, repo.ErrChartDirNotFound)
		_, err = executeRoot(t, "show", "chart", "demo//../web")
		require.ErrorIs(t, err, repo.ErrInvalidChartDir)
	})

	t.Run("URL as the chart name", func(t *testing.T) {
		newRepoFixture(t, "main")
		p := newTestProject(t)
		for name, shown := range map[string]string{
			"https://example.org/x":                          "https://example.org/x",
			"https://example.org/x//charts/web":              "https://example.org/x//charts/web",
			"https://url-user:url-s3cret@example.org/x//web": "https://example.org/x//web",
		} {
			_, _, err := p.run(newInstallCmd, name)
			require.EqualError(t, err, fmt.Sprintf("Repo checkout failed: invalid repo name: %q", shown))
		}
		_, _, err := p.run(newInstallCmd, "//url-user:url-s3cret@example.org/x")
		require.ErrorIs(t, err, repo.ErrInvalidName)
		require.NotContains(t, err.Error(), "url-s3cret")
	})
}

func TestGitDependencyPath(t *testing.T) {
	type dependency struct{ name, repository, version string }
	parentMetadata := func(dependencies ...dependency) string {
		text := metadataOf("parent", "1.0.0") + "dependencies:\n"
		for _, d := range dependencies {
			text += fmt.Sprintf("  - {name: %s, repository: %q, version: %q}\n", d.name, d.repository, d.version)
		}
		return text
	}
	render := func(t *testing.T, dependencies ...dependency) (string, error) {
		t.Helper()
		parent := newLintChart(t, "compose.yaml", "services:\n  parent:\n    image: nginx\n")
		addChartFile(t, parent, "Chart.yaml", parentMetadata(dependencies...))
		out, _, err := runTeachart(t, "template", "--dir", parent)
		return out, err
	}

	t.Run("versions", func(t *testing.T) {
		f := newChartsRepo(t)
		t.Chdir(t.TempDir())
		out, err := render(t, dependency{"web", "git+" + f.url + "//charts/web", "1.0.0"}, dependency{"db", "git+" + f.url + "//charts/db/", "2.0.0"})
		require.NoError(t, err)
		for service, want := range map[string]bool{"web-one:": true, "db-two:": true, "web-two:": false} {
			require.Equal(t, want, strings.Contains(out, service), service)
		}
		out, err = render(t, dependency{"web", "git+" + f.url + "//charts/web", ""})
		require.NoError(t, err)
		require.Contains(t, out, "web-two:")

		f.commitIn("charts/web", metadataOf("web", "1.2.0"), "web-three", "web-v1.2.0")
		for _, version := range []string{"", "1.2.0", "v1.2.0", "web-v1.2.0"} {
			out, err = render(t, dependency{"web", "git+" + f.url + "//charts/web", version})
			require.NoError(t, err)
			require.Contains(t, out, "web-three:")
		}
		cache, err := f.global.DependencyCacheDir()
		require.NoError(t, err)
		repositories, err := filepath.Glob(filepath.Join(cache, "*", ".git"))
		require.NoError(t, err)
		require.Len(t, repositories, 1)

		_, err = render(t, dependency{"frontend", "git+" + f.url + "//charts/web", "1.0.0"})
		require.ErrorContains(t, err, `fetched chart name "web" does not match declared name "frontend"`)
		_, err = render(t, dependency{"none", "git+" + f.url + "//charts/none", ""})
		require.ErrorIs(t, err, repo.ErrChartDirNotFound)
		_, err = render(t, dependency{"web", "git+" + f.url + "//../web", ""})
		require.ErrorIs(t, err, repo.ErrInvalidChartDir)
	})

	t.Run("sibling", func(t *testing.T) {
		f := newChartsRepo(t)
		sibling := metadataOf("api", "1.0.0") + "dependencies:\n  - {name: db, repository: \"file://../db\"}\n"
		f.commitIn("charts/api", sibling, "api", "api-1.0.0")
		f.commitIn("charts/db", metadataOf("db", "3.0.0"), "db-three", "db-3.0.0")
		f.success("update", "demo")
		t.Chdir(t.TempDir())
		dependent, err := render(t, dependency{"api", "git+" + f.url + "//charts/api", "1.0.0"})
		require.NoError(t, err)
		direct, err := executeRoot(t, "template", "demo//charts/api")
		require.NoError(t, err)
		for _, out := range []string{dependent, direct} {
			require.Contains(t, out, "api:")
			require.Contains(t, out, "db-two:")
			require.NotContains(t, out, "db-three:")
		}
	})

	t.Run("credentials", func(t *testing.T) {
		f := newChartsRepo(t)
		t.Chdir(t.TempDir())
		var mu sync.Mutex
		var otherRequests, leaked int
		var paths []string
		git := gitHTTPHandler(t, f.dir)
		own := httptest.NewTLSServer(requireBasicAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			git.ServeHTTP(w, r)
		})))
		t.Cleanup(own.Close)
		other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			otherRequests++
			if r.Header.Get("Authorization") != "" {
				leaked++
			}
			mu.Unlock()
			git.ServeHTTP(w, r)
		}))
		t.Cleanup(other.Close)
		original := client.Protocols["https"]
		client.InstallProtocol("https", githttp.NewClient(own.Client()))
		t.Cleanup(func() { client.InstallProtocol("https", original) })

		f.commitIn("charts/parent", parentMetadata(
			dependency{"db", "git+" + own.URL + "/.git//charts/db", "2.0.0"},
			dependency{"web", "git+" + other.URL + "/.git//charts/web", "1.0.0"},
		), "parent", "parent-1.0.0")
		f.success("update", "demo")
		f.setRemote(own.URL + "/.git")
		out, err := executeRoot(t, "template", "demo//charts/parent", "--username", versionUser, "--password", versionPassword)
		require.NoError(t, err)
		require.Contains(t, out, "db-two:")
		require.Contains(t, out, "web-one:")
		mu.Lock()
		defer mu.Unlock()
		require.NotEmpty(t, paths)
		for _, path := range paths {
			require.NotContains(t, path, "charts")
		}
		require.Positive(t, otherRequests)
		require.Zero(t, leaked)
	})
}

func TestRepoWithMultipleCharts(t *testing.T) {
	const list = "\n  demo//charts/db\n  demo//charts/web"
	f := newChartsRepo(t)
	f.success("remove", "demo")
	out := f.success("add", "demo", f.url)
	require.True(t, strings.HasSuffix(out, "added, available charts:"+list), out)
	require.Equal(t, "repo `demo` updated, available charts:"+list, f.success("update", "demo"))
	require.Equal(t, []string{"NAME", "URL", "VERSION", "demo", f.url, "-"}, strings.Fields(f.success("list")))

	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"show", "chart", "demo"}, {"show", "chart", "demo", "--version", "1.0.0"}, {"template", "demo"}, {"show", "versions", "demo"}} {
		_, err := executeRoot(t, args...)
		require.ErrorContains(t, err, "repo `demo` has no chart in its root, use one of:"+list, args)
	}
	p := newTestProject(t)
	require.ErrorContains(t, p.requireUnchanged(newInstallCmd, "demo"), list)

	// The list must not depend on which version was used last.
	require.NoError(t, f.checkout("demo//charts/web", "1.0.0", ""))
	require.NoFileExists(t, filepath.Join(f.root, "demo/charts/db/Chart.yaml"))
	require.Equal(t, "repo `demo` updated, available charts:"+list, f.success("update", "demo"))
	f.commitIn("stable/deep/api", metadataOf("api", "1.0.0"), "api", "")
	require.Equal(t, "repo `demo` updated, available charts:"+list+"\n  demo//stable/deep/api", f.success("update"))

	t.Run("without charts", func(t *testing.T) {
		f := newRepoFixture(t, "main")
		addChartFile(t, f.dir, "docs/README.md", "none")
		f.git("add", ".")
		f.commit("")
		_, err := f.run("add", "demo", f.url)
		require.ErrorIs(t, err, repo.ErrNotChart)
		require.NoDirExists(t, filepath.Join(f.root, "demo"))
	})

	t.Run("moved root chart", func(t *testing.T) {
		f := newRepoFixture(t, "main")
		tagged := f.commitIn(".", demoMetadata("1.0.0"), "root", "v1.0.0")
		f.git("rm", "-r", "-q", ".")
		f.commitIn("charts/web", metadataOf("web", "2.0.0"), "web", "")
		f.success("add", "demo", f.url)
		const versions = "VERSION  NOTE\nv1.0.0   latest\n"
		require.Equal(t, versions, showVersions(t, "demo"))
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "demo")
		require.Equal(t, tagged, p.record().Chart.ResolvedCommit)

		require.NoError(t, f.checkout("demo//charts/web", "", f.git("rev-parse", "HEAD")))
		require.Equal(t, versions, showVersions(t, "demo"))
		out, err := executeRoot(t, "template", "demo")
		require.NoError(t, err)
		require.Contains(t, out, "root:")

		f.git("tag", "v2.0.0")
		f.success("update", "demo")
		for _, args := range [][]string{{"show", "versions", "demo"}, {"template", "demo"}} {
			_, err := executeRoot(t, args...)
			require.ErrorContains(t, err, "use one of:\n  demo//charts/web")
		}
	})

	t.Run("root chart", func(t *testing.T) {
		f := newRepoFixture(t, "main")
		f.commitIn("charts/lib", metadataOf("lib", "0.1.0"), "lib", "")
		f.commit(demoMetadata("1.0.0"))
		f.git("tag", "v1.0.0")
		f.requireAdded("v1.0.0")
		require.Equal(t, "repo `demo` updated, latest tag: v1.0.0", f.success("update", "demo"))
		require.Equal(t, []string{"NAME", "URL", "VERSION", "demo", f.url, "v1.0.0"}, strings.Fields(f.success("list")))
		require.Equal(t, "VERSION  NOTE\nv1.0.0   latest\n", showVersions(t, "demo"))
	})
}

func TestVersionsWithMultipleCharts(t *testing.T) {
	const ref = "demo//charts/web"
	f := newChartsRepo(t)
	f.commitIn("charts/web", metadataOf("web", "1.2.0-rc.1"), "web", "web-1.2.0-rc.1")
	f.commitIn("charts/api", metadataOf("api", "9.0.0"), "api", "web-api-9.0.0")
	t.Chdir(t.TempDir())
	require.Equal(t, "VERSION  NOTE\n1.1.0    latest\n1.0.0\n", showVersions(t, ref))
	require.Equal(t, "VERSION     NOTE\n1.2.0-rc.1  pre-release\n1.1.0       latest\n1.0.0\n", showVersions(t, ref, "--devel"))
	require.Equal(t, "VERSION  NOTE\n2.0.0    latest\n", showVersions(t, "demo//charts/db"))

	newFakeDocker(t)
	installed := map[string]*testProject{}
	for _, version := range []string{"", "1.1.0", "v1.1.0", "web-1.1.0"} {
		p := newTestProject(t)
		p.mustRun(newInstallCmd, ref, "--version", version)
		require.Equal(t, version, p.record().Chart.Version)
		p.checkUpdates(upToDate("1.1.0"))
		installed[version] = p
	}
	f.commitIn("charts/db", metadataOf("db", "3.0.0"), "db", "db-3.0.0")
	f.commit("")
	f.git("tag", "v8.0.0")
	for _, p := range installed {
		p.checkUpdates(upToDate("1.1.0"))
		p.checkUpdates(updateTo("1.1.0", "1.2.0-rc.1"), "--devel")
	}
	recordedProject(t, release.Chart{Source: "git", Ref: ref, ResolvedCommit: f.git("rev-parse", "db-3.0.0")}).
		checkUpdates("Latest version: 1.1.0\n" + cannotTell + "no version tag of the source points to the installed commit\n")

	f.commitIn("charts/web", metadataOf("web", "1.3.0"), "web", "web-v1.3.0")
	require.Equal(t, "VERSION  NOTE\nv1.3.0   latest\n1.1.0\n1.0.0\n", showVersions(t, ref))
	for version, p := range installed {
		p.checkUpdates(updateTo("1.1.0", "v1.3.0"))
		p.mustRun(newUpgradeCmd, "--version", "v1.3.0")
		require.Equal(t, "1.3.0", p.record().Chart.ChartVersion, version)
		p.checkUpdates(upToDate("v1.3.0"))
	}

	t.Run("shared tags", func(t *testing.T) {
		f := newRepoFixture(t, "main")
		f.commitIn("charts/web", metadataOf("web", "1.0.0"), "web", "v1.0.0")
		f.success("add", "demo", f.url)
		p := newTestProject(t)
		p.mustRun(newInstallCmd, ref)
		f.commitIn("charts/db", metadataOf("db", "2.0.0"), "db", "db-2.0.0")
		require.Equal(t, "VERSION  NOTE\nv1.0.0   latest\n", showVersions(t, ref))
		p.checkUpdates(upToDate("v1.0.0"))
		f.commitIn("charts/web", metadataOf("web", "1.1.0"), "web", "web-1.1.0")
		p.checkUpdates(updateTo("v1.0.0", "1.1.0"))
	})
}
