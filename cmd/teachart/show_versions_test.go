// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/repo"
)

const (
	versionUser     = "chart-reader"
	versionPassword = "chart-reader-s3cret"
)

// newTaggedRepo adds a repo named demo before it creates the tags, oldest first.
func newTaggedRepo(t *testing.T, tags ...string) *repoFixture {
	t.Helper()
	f := newRepoFixture(t, "main")
	f.commit(demoMetadata("0.0.1"))
	f.success("add", "demo", f.url)
	for _, tag := range tags {
		f.commit("")
		f.git("tag", tag)
	}
	return f
}

func (f *repoFixture) removeTags(tags ...string) {
	f.t.Helper()
	f.git(append([]string{"tag", "-d"}, tags...)...)
}

func (f *repoFixture) setRemote(url string) {
	f.t.Helper()
	f.git("-C", filepath.Join(f.root, "demo"), "remote", "set-url", "origin", url)
}

func isolateHelm(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	// A configured login keeps ORAS from looking for the system credential store.
	config := filepath.Join(root, "config.json")
	require.NoError(t, os.WriteFile(config, []byte(`{"auths":{"unused.example.com":{"auth":"dTpw"}}}`), 0o600))
	t.Setenv("DOCKER_CONFIG", root)
	t.Setenv("HELM_REGISTRY_CONFIG", config)
	t.Setenv("HELM_CONFIG_HOME", root)
	t.Setenv("HELM_CACHE_HOME", root)
	t.Setenv("HELM_DATA_HOME", root)
}

func serveTest(t *testing.T, handler http.HandlerFunc) (url string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func closedServer(t *testing.T) (url string) {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	return server.URL
}

type indexServer struct {
	url      string
	versions []string
	requests atomic.Int32
}

// newIndexServer serves versions of the chart demo next to another chart.
func newIndexServer(t *testing.T, versions ...string) *indexServer {
	t.Helper()
	isolateHelm(t)
	s := &indexServer{versions: versions}
	s.url = serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		_, _ = fmt.Fprint(w, "apiVersion: v1\nentries:\n  other:\n  - {apiVersion: v2, name: other, version: 9.0.0}\n  demo:\n")
		for _, version := range s.versions {
			_, _ = fmt.Fprintf(w, "  - {apiVersion: v2, name: demo, version: %q}\n", version)
		}
	})
	return s
}

func requireBasicAuth(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != versionUser || password != versionPassword {
			w.Header().Set("WWW-Authenticate", `Basic realm="charts"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	}
}

func gitHTTPHandler(t *testing.T, dir string) http.Handler {
	t.Helper()
	path, err := exec.LookPath("git")
	require.NoError(t, err)
	return &cgi.Handler{
		Path: path,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"},
	}
}

func showVersions(t *testing.T, args ...string) string {
	t.Helper()
	out, err := executeRoot(t, append([]string{"show", "versions"}, args...)...)
	require.NoError(t, err)
	return out
}

func TestShowVersionsGit(t *testing.T) {
	newTaggedRepo(t, "v1.0.0", "v2.0.0", "v1.0.5")
	want := "VERSION  NOTE\nv2.0.0   latest\nv1.0.5\nv1.0.0\n"
	assert.Equal(t, want, showVersions(t, "demo"))
	assert.Equal(t, want, showVersions(t, "demo", "--devel"))

	_, err := executeRoot(t, "show", "versions")
	require.ErrorContains(t, err, "should provide a repo name")
	require.ErrorContains(t, err, "teachart show versions CHART")
}

func TestShowVersionsPrerelease(t *testing.T) {
	newTaggedRepo(t, "v1.0.0", "v2.0.0", "v2.1.0-rc.1", "v2.0.0-rc.1")
	assert.Equal(t, "VERSION  NOTE\nv2.0.0   latest\nv1.0.0\n", showVersions(t, "demo"))
	assert.Equal(t, `VERSION      NOTE
v2.1.0-rc.1  pre-release
v2.0.0       latest
v2.0.0-rc.1  pre-release
v1.0.0
`, showVersions(t, "demo", "--devel"))
}

func TestShowVersionsHelmRepo(t *testing.T) {
	s := newIndexServer(t, "1.2.0", "1.10.0", "2.0.0-rc.1", "1.9.0")
	assert.Equal(t, "VERSION  NOTE\n1.10.0   latest\n1.9.0\n1.2.0\n", showVersions(t, "--repo", s.url, "demo"))
	assert.Equal(t, `VERSION     NOTE
2.0.0-rc.1  pre-release
1.10.0      latest
1.9.0
1.2.0
`, showVersions(t, "--repo", s.url, "demo", "--devel"))
}

func TestShowVersionsLocal(t *testing.T) {
	const version = "1.0.0-rc.1"
	dir := writePackageChart(t, map[string]string{"Chart.yaml": demoMetadata(version)})
	archive, err := helmchart.Package(dir, t.TempDir())
	require.NoError(t, err)
	s := newIndexServer(t, "9.0.0")
	want := "VERSION     NOTE\n" + version + "  pre-release\n"
	for _, args := range [][]string{
		{dir}, {archive}, {"--dir", dir}, {"--dir", archive}, {"--dir", dir, "other"}, {"--dir", dir, "--repo", s.url},
	} {
		assert.Equal(t, want, showVersions(t, args...), "%v", args)
	}
	assert.Zero(t, s.requests.Load())
}

func TestShowVersionsRejectsFlags(t *testing.T) {
	s := newIndexServer(t, "1.0.0")
	for flag, value := range map[string]string{"version": "latest", "commit": "abc", "chart-type": "auto"} {
		for _, args := range [][]string{
			{"show", "versions", "demo", "--repo", s.url, "--" + flag, value},
			{"show", "--" + flag, value, "versions", "demo", "--repo", s.url},
		} {
			out, err := executeRoot(t, args...)
			require.ErrorContains(t, err, "--"+flag+" cannot be used")
			assert.Empty(t, out)
		}
	}
	_, err := executeRoot(t, "show", "versions", "demo", "-v", "1.0.0")
	require.ErrorContains(t, err, "--version cannot be used")
	assert.Zero(t, s.requests.Load())

	help, err := executeRoot(t, "show", "versions", "--help")
	require.NoError(t, err)
	other, err := executeRoot(t, "show", "values", "--help")
	require.NoError(t, err)
	for _, flag := range []string{"--version ", "--commit ", "--chart-type "} {
		assert.NotContains(t, help, "  "+flag)
		assert.NotContains(t, help, "-v, "+flag)
		assert.Contains(t, other, flag)
	}
	for _, flag := range []string{"--devel", "--repo", "--dir", "--username"} {
		assert.Contains(t, help, flag)
	}
}

func TestShowVersionsReadOnly(t *testing.T) {
	f := newTaggedRepo(t)
	f.publish("v1.0.0")
	f.success("update", "demo")
	before, list := snapshot(t, f.root), f.success("list")
	f.publish("v2.0.0")
	assert.Equal(t, "VERSION  NOTE\nv2.0.0   latest\nv1.0.0\n", showVersions(t, "demo"))
	assert.Equal(t, before, snapshot(t, f.root))
	assert.Equal(t, list, f.success("list"))
	assert.NotContains(t, list, "v2.0.0")
}

func TestShowVersionsNonSemver(t *testing.T) {
	f := newTaggedRepo(t, "zebra", "20260102", "alpha")
	before := snapshot(t, f.root)
	want := "VERSION   NOTE\nalpha     latest\n20260102\nzebra\n"
	assert.Equal(t, want, showVersions(t, "demo"))
	assert.Equal(t, want, showVersions(t, "demo", "--devel"))
	assert.Equal(t, before, snapshot(t, f.root))
}

func TestShowVersionsOnlyPrerelease(t *testing.T) {
	const hint = "the source has no stable version. use --devel to list pre-releases\n"
	newTaggedRepo(t, "v1.0.0-rc.2", "v1.0.0-rc.1")
	assert.Equal(t, hint, showVersions(t, "demo"))
	assert.Equal(t, "VERSION      NOTE\nv1.0.0-rc.2  latest, pre-release\nv1.0.0-rc.1  pre-release\n", showVersions(t, "demo", "--devel"))

	s := newIndexServer(t, "1.0.0-rc.1", "1.0.0-rc.2")
	assert.Equal(t, hint, showVersions(t, "demo", "--repo", s.url))
	assert.Equal(t, "VERSION     NOTE\n1.0.0-rc.2  pre-release\n1.0.0-rc.1  pre-release\n", showVersions(t, "demo", "--repo", s.url, "--devel"))
}

func TestShowVersionsNoTags(t *testing.T) {
	newTaggedRepo(t)
	assert.Equal(t, "the source has no version tags\n", showVersions(t, "demo"))
}

func TestShowVersionsEqualTags(t *testing.T) {
	for _, tags := range [][]string{{"v1.0.0", "1.0.0"}, {"1.0.0", "v1.0.0"}} {
		t.Run(tags[1]+" is newer", func(t *testing.T) {
			f := newTaggedRepo(t, tags...)
			assert.Equal(t, fmt.Sprintf("VERSION  NOTE\n%-7s  latest\n%s\n", tags[1], tags[0]), showVersions(t, "demo"))
			newFakeDocker(t)
			for _, installed := range tags {
				for _, recorded := range []string{installed, "latest"} {
					p := recordedProject(t, release.Chart{Source: "git", Version: recorded, ResolvedCommit: f.git("rev-parse", installed)})
					out, err := p.root("status", "--check-updates")
					require.NoError(t, err)
					assert.Contains(t, out, "Latest version: "+tags[1]+"\nUp to date\n")
					assert.NotContains(t, out, "Update available")
				}
			}
		})
	}
}

func TestShowVersionsNotFound(t *testing.T) {
	newRepoFixture(t, "main")
	s := newIndexServer(t, "1.0.0")
	missing := filepath.Join(t.TempDir(), "missing")
	for name, tc := range map[string]struct {
		want string
		args []string
	}{
		"git name":      {"repo `absent` does not exist. use `repo add`", []string{"absent"}},
		"helm chart":    {`chart "absent" not found in Helm repository ` + s.url, []string{"absent", "--repo", s.url}},
		"local path":    {missing, []string{missing}},
		"relative path": {"./missing", []string{"./missing"}},
		"dir":           {missing, []string{"--dir", missing}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := executeRoot(t, append([]string{"show", "versions"}, tc.args...)...)
			require.ErrorContains(t, err, tc.want)
			assert.Empty(t, out)
		})
	}
}

func TestShowVersionsNonCommitTag(t *testing.T) {
	f := newTaggedRepo(t, "v1.0.0", "v2.0.0")
	f.git("tag", "v3.0.0", "HEAD^{tree}")
	assert.Equal(t, "VERSION  NOTE\nv2.0.0   latest\nv1.0.0\n", showVersions(t, "demo"))
}

func TestVersionsAuth(t *testing.T) {
	sources := map[string]func(*testing.T) (install []string, record release.Chart){
		"git": func(t *testing.T) ([]string, release.Chart) {
			f := newDemoRepo(t)
			f.setRemote(serveTest(t, requireBasicAuth(gitHTTPHandler(t, f.dir))) + "/.git")
			return []string{"demo"}, release.Chart{Source: "git"}
		},
		"repo": func(t *testing.T) ([]string, release.Chart) {
			isolateHelm(t)
			setHelmDirs(t)
			dir := t.TempDir()
			_, err := helmchart.Package(teaTestChart(t), dir)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "index.yaml"),
				[]byte("apiVersion: v1\nentries:\n  demo:\n  - {apiVersion: v2, name: demo, version: 0.1.0, urls: [demo-0.1.0.tgz]}\n"), 0o644))
			url := serveTest(t, requireBasicAuth(http.FileServer(http.Dir(dir))))
			return []string{"demo", "--repo", url}, release.Chart{Source: "repo"}
		},
	}
	login := []string{"--username", versionUser, "--password", versionPassword}
	for name, setup := range sources {
		t.Run(name, func(t *testing.T) {
			source, want := setup(t)
			show := append([]string{"show", "versions"}, source...)
			newFakeDocker(t)
			p := newTestProject(t)
			p.mustRun(newInstallCmd, append(source, login...)...)
			require.Equal(t, want.Source, p.record().Chart.Source)

			for _, credentials := range [][]string{nil, {"--username", versionUser, "--password", "wrong-s3cret"}} {
				_, err := executeRoot(t, append(show, credentials...)...)
				require.ErrorContains(t, err, "use --username and --password")
				assert.NotContains(t, err.Error(), "s3cret")

				out, err := p.root(append([]string{"status", "--check-updates"}, credentials...)...)
				require.Error(t, err)
				assert.Contains(t, out, "Update check failed: ")
				assert.Contains(t, out, "use --username and --password")
				assert.NotContains(t, out, "Up to date")
				assert.NotContains(t, out+err.Error(), "s3cret")
			}

			out, err := executeRoot(t, append(show, login...)...)
			require.NoError(t, err)
			assert.Equal(t, "VERSION  NOTE\n0.1.0    latest\n", out)
			out, err = p.root(append([]string{"status", "--check-updates"}, login...)...)
			require.NoError(t, err)
			assert.Contains(t, out, "Up to date\n")
			assert.NotContains(t, out, versionPassword)
			for file, content := range snapshot(t, p.path()) {
				assert.NotContains(t, content, versionPassword, file)
			}
		})
	}

	t.Run("ssh hint", func(t *testing.T) {
		for _, err := range []error{
			transport.ErrAuthenticationRequired,
			repo.ErrNoSSHAgent,
		} {
			hinted := withAuthHint(err, true)
			require.ErrorIs(t, hinted, err)
			assert.ErrorContains(t, hinted, "use --private-key")
			assert.NotContains(t, hinted.Error(), "--username")
		}
	})
}

func TestVersionsWithoutSSHAgent(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	if runtime.GOOS == "windows" {
		// An agent is found there without the variable.
		original := ssh.DefaultAuthBuilder
		ssh.DefaultAuthBuilder = func(string) (ssh.AuthMethod, error) {
			return nil, errors.New(`error creating SSH agent: "could not detect an agent"`)
		}
		t.Cleanup(func() { ssh.DefaultAuthBuilder = original })
	}
	f := newTaggedRepo(t)
	for _, remote := range []string{"git@127.0.0.1:team/demo", "git@127.0.0.1:team/demo@v2"} {
		f.setRemote(remote)
		_, err := executeRoot(t, "show", "versions", "demo")
		require.ErrorIs(t, err, repo.ErrNoSSHAgent)
		require.EqualError(t, err, "repo `demo`: list remote Git tags: no SSH agent is available. "+
			"The source may need authentication, use --private-key")
	}
}

func TestVersionsRedactsURL(t *testing.T) {
	isolateHelm(t)
	f := newTaggedRepo(t, "v1.0.0")
	newFakeDocker(t)
	denied := serveTest(t, requireBasicAuth(http.NotFoundHandler()))
	broken := serveTest(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	check := func(t *testing.T, out string, err error) {
		t.Helper()
		require.Error(t, err)
		for _, secret := range []string{"url-user", "url-s3cret"} {
			assert.NotContains(t, out+err.Error(), secret)
		}
	}
	for name, server := range map[string]string{"denied": denied, "broken": broken, "closed": closedServer(t)} {
		t.Run(name, func(t *testing.T) {
			url := strings.Replace(server, "://", "://url-user:url-s3cret@", 1)
			f.setRemote(url + "/demo.git")
			out, err := executeRoot(t, "show", "versions", "demo")
			check(t, out, err)
			out, err = recordedProject(t, release.Chart{Source: "git", ResolvedCommit: strings.Repeat("a", 40)}).root("status", "--check-updates")
			check(t, out, err)
			assert.Contains(t, out, "Update check failed: ")
			out, err = executeRoot(t, "show", "versions", "--repo", url, "demo")
			check(t, out, err)
			out, err = recordedProject(t, release.Chart{Source: "repo", RepoURL: url}).root("status", "--check-updates")
			check(t, out, err)
			assert.Contains(t, out, "Update check failed: ")
		})
	}
	t.Run("unescaped password", func(t *testing.T) {
		for _, url := range []string{
			"http://localhost:1/url-s3cret@example.org",
			"http://localhost:1?url-s3cret@example.org",
			"http://url-user:url-s3cret@localhost:1/url-s3cret@example.org",
		} {
			f.setRemote(url + "/demo.git")
			for _, args := range [][]string{{"demo"}, {"demo", "--repo", url}} {
				out, err := executeRoot(t, append([]string{"show", "versions"}, args...)...)
				check(t, out, err)
				assert.NotContains(t, err.Error(), "localhost")
				assert.NotContains(t, err.Error(), "dial")
			}
		}
	})
	t.Run("as a local path", func(t *testing.T) {
		out, err := executeRoot(t, "show", "versions", "--dir", "https://url-user:url-s3/cret@example.org/demo")
		check(t, out, err)
		assert.NotContains(t, err.Error(), "url-s3")
	})
	t.Run("without ://", func(t *testing.T) {
		for _, url := range []string{
			"url-user:url-s3cret@127.0.0.1:1/charts",
			"https:/url-user:url-s3cret@127.0.0.1:1/charts",
			"//url-user:url-s3cret@127.0.0.1:1/charts",
			"url-user:url-s3cret@127.0.0.1:1/charts?next=http://example.org",
		} {
			out, err := executeRoot(t, "show", "versions", "demo", "--repo", url)
			check(t, out, err)
			assert.ErrorContains(t, err, `chart "demo" in the given Helm repository: the URL must start with a scheme such as "https://"`)
		}
	})
	t.Run("as the chart name", func(t *testing.T) {
		out, err := executeRoot(t, "show", "versions", "https://url-user:url-s3cret@example.org/demo.git")
		check(t, out, err)
		assert.ErrorContains(t, err, "https://example.org/demo.git")
		out, err = executeRoot(t, "show", "versions", "https://url-user:url-s3cret@example.org/demo", "--repo", newIndexServer(t).url)
		check(t, out, err)
		assert.ErrorContains(t, err, "https://example.org/demo")
	})
}

func TestVersionsHidesCredentialsEverywhere(t *testing.T) {
	s := newIndexServer(t, "1.0.0")
	f := newTaggedRepo(t, "v1.0.0")
	newFakeDocker(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	digest := "@sha256:" + strings.Repeat("a", 64)
	for name, value := range map[string]string{
		"with scheme":        "http://url-user:url-s3cret@127.0.0.1:1/demo",
		"oci":                "oci://url-user:url-s3cret@127.0.0.1:1/demo",
		"oci digest":         "oci://url-user:url-s3cret@127.0.0.1:1/demo" + digest,
		"without scheme":     "url-user:url-s3cret@127.0.0.1:1/demo",
		"without path":       "url-user:url-s3cret@127.0.0.1",
		"digest":             "url-user:url-s3cret@127.0.0.1:1/demo" + digest,
		"one slash":          "https:/url-user:url-s3cret@127.0.0.1:1/demo",
		"two slashes":        "//url-user:url-s3cret@127.0.0.1:1/demo",
		"late at":            "http://url-user:url-s3cret@127.0.0.1:1/none?token=url-s3cret@url-s3cret",
		"password with /":    "http://url-user:url-s3cret/url-s3cret@127.0.0.1:1/demo",
		"password with :":    "http://url-user:url-s3cret:url-s3cret@127.0.0.1:1/demo",
		"password with ://":  "http://url-user:url-s3cret://url-s3cret@127.0.0.1:1/demo",
		"no scheme and /":    "url-user:url-s3cret/url-s3cret@127.0.0.1:1/demo",
		"no scheme and :":    "url-user:url-s3cret:url-s3cret@127.0.0.1:1/demo",
		"no scheme and ://":  "url-user:url-s3cret://url-s3cret@127.0.0.1:1/demo",
		"another URL inside": "url-user:url-s3cret@127.0.0.1:1/demo?next=http://example.org",
	} {
		t.Run(name, func(t *testing.T) {
			check := func(use, out string, err error) {
				t.Helper()
				require.Error(t, err, use)
				for _, secret := range []string{"url-user", "url-s3cret"} {
					assert.NotContains(t, out+err.Error(), secret, use)
				}
			}
			for use, args := range map[string][]string{
				"chart":           {value},
				"chart in repo":   {value, "--repo", s.url},
				"chart, bad repo": {value, "--repo", "charts"},
				"dir":             {"--dir", value},
				"repo":            {"demo", "--repo", value},
			} {
				out, err := executeRoot(t, append([]string{"show", "versions"}, args...)...)
				check(use, out, err)
			}
			f.setRemote(value)
			out, err := executeRoot(t, "show", "versions", "demo")
			check("remote", out, err)
			out, err = recordedProject(t, release.Chart{Source: "git", ResolvedCommit: strings.Repeat("a", 40)}).root("status", "--check-updates")
			check("remote in status", out, err)
			assert.Contains(t, out, "Update check failed: ")
		})
	}
}

func TestVersionsShowsNamesWithAt(t *testing.T) {
	newRepoFixture(t, "main")
	isolateHelm(t)
	for _, name := range []string{"git@127.0.0.1:team/demo", "./team@example/demo"} {
		_, err := executeRoot(t, "show", "versions", name)
		require.EqualError(t, err, "`"+name+"` is neither an existing path nor a valid repo name")
	}
	missing := filepath.Join(t.TempDir(), "team@example")
	_, err := executeRoot(t, "show", "versions", "--dir", missing)
	require.ErrorContains(t, err, "chart "+missing+": ")

	t.Chdir(t.TempDir())
	names := []string{"team@example"}
	if runtime.GOOS != "windows" {
		names = append(names, "user:team@example")
	}
	for _, name := range names {
		addChartFile(t, name, "Chart.yaml", demoMetadata("1.0.0"))
		assert.Equal(t, "VERSION  NOTE\n1.0.0\n", showVersions(t, name))
	}
}

func TestVersionsHidesURLWithLateAt(t *testing.T) {
	const hint = `escape these characters if they belong to the user name or password`
	s := newIndexServer(t, "1.0.0")
	f := newTaggedRepo(t, "v1.0.0")
	newFakeDocker(t)
	broken := serveTest(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	check := func(t *testing.T, text string, want ...string) {
		t.Helper()
		for _, part := range append(want, hint) {
			assert.Contains(t, text, part)
		}
		for _, part := range []string{"://", "127.0.0.1", "abc", "tail-s3cret", "team"} {
			assert.NotContains(t, text, part)
		}
	}
	for name, suffix := range map[string]string{"query": "/none?token=abc@tail-s3cret", "path": "/@team/charts"} {
		t.Run(name, func(t *testing.T) {
			_, err := executeRoot(t, "show", "versions", "demo", "--repo", broken+suffix)
			require.Error(t, err)
			check(t, err.Error(), "in the given Helm repository: the request failed")
			out, err := recordedProject(t, release.Chart{Source: "repo", RepoURL: broken + suffix}).root("status", "--check-updates")
			require.Error(t, err)
			_, reason, _ := strings.Cut(out, "Update check failed: ")
			check(t, reason, "in the given Helm repository: the request failed")

			_, err = executeRoot(t, "show", "versions", "absent", "--repo", s.url+suffix)
			require.Error(t, err)
			check(t, err.Error(), `chart "absent" not found in the given Helm repository`)

			f.setRemote(broken + suffix)
			_, err = executeRoot(t, "show", "versions", "demo")
			require.Error(t, err)
			check(t, err.Error(), "repo `demo`: list remote Git tags: the request failed")
			_, err = executeRoot(t, "show", "versions", broken+suffix)
			require.Error(t, err)
			check(t, err.Error(), "the given Git repository")
		})
	}

	t.Run("digest", func(t *testing.T) {
		ref := "https://127.0.0.1:1/demo@sha256:" + strings.Repeat("a", 64)
		_, err := executeRoot(t, "show", "versions", ref)
		require.EqualError(t, err, "`"+ref+"` is neither an existing path nor a valid repo name")
	})
	t.Run("timeout", func(t *testing.T) {
		original := versionQueryTimeout
		versionQueryTimeout = 0
		t.Cleanup(func() { versionQueryTimeout = original })
		_, err := executeRoot(t, "show", "versions", "demo", "--repo", s.url+"/@team/charts")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		check(t, err.Error(), "timed out")
	})
	t.Run("works", func(t *testing.T) {
		assert.Contains(t, showVersions(t, "demo", "--repo", s.url+"/@team/charts"), "1.0.0")
	})
	t.Run("credentials before the host", func(t *testing.T) {
		url := strings.Replace(s.url, "://", "://url-user:url-s3cret@", 1)
		_, err := executeRoot(t, "show", "versions", "absent", "--repo", url+"/charts?token=abc")
		require.EqualError(t, err, `chart "absent" not found in Helm repository `+s.url+"/charts")
	})
}

func TestVersionsDigestReferenceFailure(t *testing.T) {
	newFakeDocker(t)
	isolateHelm(t)
	stop := make(chan struct{})
	slow := serveTest(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	})
	t.Cleanup(func() { close(stop) })
	denied := serveTest(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	for name, tc := range map[string]struct {
		server string
		want   error
	}{
		"closed":  {closedServer(t), nil},
		"denied":  {denied, helmchart.ErrAuth},
		"timeout": {slow, context.DeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "timeout" {
				original := versionQueryTimeout
				versionQueryTimeout = 100 * time.Millisecond
				t.Cleanup(func() { versionQueryTimeout = original })
			}
			ref := "oci://" + strings.TrimPrefix(tc.server, "http://") + "/charts/demo@sha256:" + strings.Repeat("a", 64)
			_, showErr := executeRoot(t, "show", "versions", ref)
			require.ErrorContains(t, showErr, ref)
			out, statusErr := recordedProject(t, release.Chart{Source: "oci", Ref: ref}).root("status", "--check-updates")
			require.Error(t, statusErr)
			_, reason, _ := strings.Cut(out, "Update check failed: ")
			assert.Contains(t, reason, ref)
			if tc.want != nil {
				require.ErrorIs(t, showErr, tc.want)
				require.ErrorIs(t, statusErr, tc.want)
			}
		})
	}
}

func TestShowVersionsControlCharacters(t *testing.T) {
	var out bytes.Buffer
	versions := &chartVersions{list: []chartVersion{{version: "\x1b[31mred\u009b"}}, kind: helmchart.SourceGit}
	require.NoError(t, printVersions(&out, versions, false))
	assert.Equal(t, "VERSION  NOTE\n[31mred\n", out.String())
}
