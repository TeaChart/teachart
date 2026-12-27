// Copyright © 2026 TeaChart Authors

package cmd

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/release"
)

const (
	containerTable = "SERVICE  CONTAINER   STATE    STATUS  PORTS\nweb      demo-web-1  running  Up      \n"
	installedInfo  = "Updated: 2026-01-02T03:04:05Z\n"
)

// newFakeDocker replaces the Docker daemon with one that runs a single container of the project demo.
func newFakeDocker(t *testing.T) {
	t.Helper()
	fakeDocker(t, func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`[{"Id":"abc","Names":["/demo-web-1"],"State":"running","Status":"Up","Labels":{
			"com.docker.compose.project":"demo","com.docker.compose.service":"web","com.docker.compose.oneoff":"False"}}]`))
	})
}

func newBrokenDocker(t *testing.T) {
	t.Helper()
	fakeDocker(t, func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"daemon is broken"}`))
	})
}

func fakeDocker(t *testing.T, list func(http.ResponseWriter)) {
	t.Helper()
	url := serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.44")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			list(w)
		case strings.HasSuffix(r.URL.Path, "/containers/abc/json"):
			_, _ = w.Write([]byte(`{"Id":"abc","Name":"/demo-web-1","State":{"Status":"running","Running":true},"Config":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKER_HOST", "tcp://"+strings.TrimPrefix(url, "http://"))
	for _, name := range []string{"DOCKER_CONTEXT", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_API_VERSION"} {
		t.Setenv(name, "")
	}
}

// recordedProject writes an install record of the chart demo without installing it.
func recordedProject(t *testing.T, chart release.Chart) *testProject {
	t.Helper()
	p := newTestProject(t)
	p.writeChart(chart)
	return p
}

func (p *testProject) writeChart(chart release.Chart) {
	p.t.Helper()
	if chart.Ref == "" {
		chart.Ref = "demo"
	}
	if chart.ChartVersion == "" {
		chart.ChartVersion = "0.0.1"
	}
	chart.Name, chart.ChartType, chart.DetectedType = "demo", "auto", "teachart"
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	require.NoError(p.t, release.Write(p.path(), &release.Release{
		Project: "demo", Revision: 1, InstalledAt: now, UpdatedAt: now, Chart: chart,
	}))
}

// checkUpdates requires the result between the installation and the containers.
func (p *testProject) checkUpdates(want string, args ...string) {
	p.t.Helper()
	before := snapshot(p.t, p.path())
	out, err := p.root(append([]string{"status", "--check-updates"}, args...)...)
	require.NoError(p.t, err, out)
	info, rest, found := strings.Cut(out, "\nUpdated: ")
	require.True(p.t, found, out)
	assert.Contains(p.t, info, "Chart version: ")
	_, rest, _ = strings.Cut(rest, "\n")
	assert.Equal(p.t, want+"\n"+containerTable, rest)
	assert.Equal(p.t, before, snapshot(p.t, p.path()))
}

func updateTo(current, target string) string {
	return "Latest version: " + target + "\nUpdate available: " + current + " -> " + target +
		", run `teachart upgrade --version " + target + "`\n"
}

func upToDate(latest string) string {
	return "Latest version: " + latest + "\nUp to date\n"
}

func TestStatusUpdateAvailable(t *testing.T) {
	sources := map[string]func(*testing.T) (install []string, publish func(string)){
		"git": func(t *testing.T) ([]string, func(string)) {
			f := newDemoRepo(t)
			return []string{"demo"}, func(version string) { f.publish(version) }
		},
		"repo": func(t *testing.T) ([]string, func(string)) {
			url, publish := newDemoHelmRepository(t)
			return []string{"demo", "--repo", url}, publish
		},
	}
	for name, setup := range sources {
		t.Run(name, func(t *testing.T) {
			install, publish := setup(t)
			newFakeDocker(t)
			p := newTestProject(t)
			p.mustRun(newInstallCmd, install...)
			publish("0.2.0")
			p.checkUpdates(updateTo("0.1.0", "0.2.0"))

			project := p.global.ProjectName
			p.global.ProjectName = "elsewhere"
			out, err := p.root("status", "--check-updates")
			require.NoError(t, err)
			assert.Contains(t, out, "run `teachart -p demo upgrade --version 0.2.0`\n")
			p.global.ProjectName = project

			p.mustRun(newUpgradeCmd, "--version", "0.2.0")
			require.Equal(t, "0.2.0", p.record().Chart.ChartVersion)
			p.checkUpdates(upToDate("0.2.0"))
		})
	}

	t.Run("special characters", func(t *testing.T) {
		f := newTaggedRepo(t, "old", "new;it's$HOME")
		newFakeDocker(t)
		p := recordedProject(t, release.Chart{Source: "git", ResolvedCommit: f.git("rev-parse", "old")})
		p.checkUpdates("Latest version: new;it's$HOME\nUpdate available: old -> new;it's$HOME, " +
			`run ` + "`" + `teachart upgrade --version 'new;it'\''s$HOME'` + "`\n")
	})

	t.Run("containers cannot be read", func(t *testing.T) {
		s := newIndexServer(t, "1.0.0")
		newBrokenDocker(t)
		out, err := recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url}).root("status", "--check-updates")
		require.ErrorContains(t, err, "daemon is broken")
		assert.NotContains(t, err.Error(), "check for updates")
		assert.Contains(t, out, updateTo("0.0.1", "1.0.0"))
	})
}

func TestStatusUpToDate(t *testing.T) {
	f := newTaggedRepo(t, "v1.0.0", "v1.1.0")
	newFakeDocker(t)
	for _, version := range []string{"latest", "v1.1.0"} {
		p := recordedProject(t, release.Chart{Source: "git", Version: version, ResolvedCommit: f.git("rev-parse", "v1.1.0")})
		p.checkUpdates(upToDate("v1.1.0"))
	}

	s := newIndexServer(t, "1.0.0", "1.1.0")
	for _, version := range []string{"1.1.0", "1.1.0+build.2", "v1.1.0", "1.1"} {
		recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: version}).checkUpdates(upToDate("1.1.0"))
	}
	s.versions = []string{"1", "2"}
	recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: "2"}).checkUpdates(upToDate("2"))
	recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: "1"}).checkUpdates(updateTo("1", "2"))
}

func TestStatusPrerelease(t *testing.T) {
	newFakeDocker(t)
	t.Run("git", func(t *testing.T) {
		f := newTaggedRepo(t, "1.9.0", "2.0.0-rc.1")
		stable := recordedProject(t, release.Chart{Source: "git", Version: "1.9.0", ResolvedCommit: f.git("rev-parse", "1.9.0")})
		stable.checkUpdates(upToDate("1.9.0"))
		stable.checkUpdates(updateTo("1.9.0", "2.0.0-rc.1"), "--devel")
		candidate := recordedProject(t, release.Chart{Source: "git", ResolvedCommit: f.git("rev-parse", "2.0.0-rc.1")})
		candidate.checkUpdates(upToDate("1.9.0"))
		f.commit("")
		f.git("tag", "2.0.0")
		candidate.checkUpdates(updateTo("2.0.0-rc.1", "2.0.0"))
		candidate.checkUpdates(updateTo("2.0.0-rc.1", "2.0.0"), "--devel")
	})
	t.Run("repo", func(t *testing.T) {
		s := newIndexServer(t, "1.9.0", "2.0.0-rc.1")
		newFakeDocker(t)
		stable := recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: "1.9.0"})
		stable.checkUpdates(upToDate("1.9.0"))
		stable.checkUpdates(updateTo("1.9.0", "2.0.0-rc.1"), "--devel")
		candidate := recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: "2.0.0-rc.1"})
		candidate.checkUpdates(upToDate("1.9.0"))
		s.versions = append(s.versions, "2.0.0")
		candidate.checkUpdates(updateTo("2.0.0-rc.1", "2.0.0"))
	})
}

func TestStatusUnknownGitVersion(t *testing.T) {
	const noTag = cannotTell + "no version tag of the source points to the installed commit\n"
	newFakeDocker(t)
	f := newTaggedRepo(t, "v1.0.0")
	untagged := f.commit("")
	for _, chart := range []release.Chart{
		{Source: "git", Version: "latest", ResolvedCommit: untagged},
		{Source: "git", Version: "v1.0.0", Commit: untagged, ResolvedCommit: untagged},
	} {
		recordedProject(t, chart).checkUpdates("Latest version: v1.0.0\n" + noTag)
	}
	recordedProject(t, release.Chart{Source: "git", Version: "nightly", ResolvedCommit: untagged}).
		checkUpdates("Latest version: v1.0.0\n" + cannotTell + "the installed version nightly cannot be compared with it\n")

	f.removeTags("v1.0.0")
	recordedProject(t, release.Chart{Source: "git", Version: "latest", ResolvedCommit: untagged}).
		checkUpdates(cannotTell + "the source has no version tags\n")
}

func TestStatusGitCurrentTag(t *testing.T) {
	newFakeDocker(t)
	t.Run("latest", func(t *testing.T) {
		f := newTaggedRepo(t, "v1.0.0")
		annotated := f.commit("")
		f.git("tag", "-a", "-m", "release", "v1.1.0")
		f.commit("")
		f.git("tag", "v1.2.0")
		recordedProject(t, release.Chart{Source: "git", Version: "latest", ResolvedCommit: annotated}).checkUpdates(updateTo("v1.1.0", "v1.2.0"))
	})
	t.Run("deleted", func(t *testing.T) {
		f := newTaggedRepo(t, "v1.0.0", "v1.1.0", "v1.2.0")
		p := recordedProject(t, release.Chart{Source: "git", Version: "v1.1.0", ResolvedCommit: f.git("rev-parse", "v1.1.0")})
		f.removeTags("v1.1.0")
		p.checkUpdates(updateTo("v1.1.0", "v1.2.0"))
		f.removeTags("v1.2.0")
		p.checkUpdates(upToDate("v1.0.0"))
	})
	t.Run("without versions", func(t *testing.T) {
		f := newTaggedRepo(t, "zebra", "alpha")
		f.git("tag", "beta")
		commit := f.git("rev-parse", "zebra")
		recordedProject(t, release.Chart{Source: "git", Version: "zebra", ResolvedCommit: commit}).checkUpdates(updateTo("zebra", "beta"))
		head := f.git("rev-parse", "HEAD")
		for _, version := range []string{"latest", "alpha", "beta"} {
			recordedProject(t, release.Chart{Source: "git", Version: version, ResolvedCommit: head}).checkUpdates(upToDate("beta"))
		}
	})
}

func TestStatusOCIPinnedReference(t *testing.T) {
	newFakeDocker(t)
	isolateHelm(t)
	url := serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/charts/demo/tags/list" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"charts/demo","tags":["latest","1.0.0","1.1.0"]}`))
		}
	})
	ref := "oci://" + strings.TrimPrefix(url, "http://") + "/charts/demo"
	for _, suffix := range []string{":1.0.0", "@sha256:" + strings.Repeat("a", 64)} {
		p := recordedProject(t, release.Chart{Source: "oci", Ref: ref + suffix, ChartVersion: "1.0.0"})
		p.checkUpdates("Latest version: 1.1.0\nUpdate available: 1.0.0 -> 1.1.0, " +
			"but the version is fixed in the source address. Install again with the new address\n")
	}
	recordedProject(t, release.Chart{Source: "oci", Ref: ref + ":1.1.0", ChartVersion: "1.1.0"}).checkUpdates(upToDate("1.1.0"))
	recordedProject(t, release.Chart{Source: "oci", Ref: ref, ChartVersion: "1.0.0"}).checkUpdates(updateTo("1.0.0", "1.1.0"))
}

func TestStatusUpdateCheckFailure(t *testing.T) {
	isolateHelm(t)
	f := newTaggedRepo(t, "v1.0.0")
	commit := f.git("rev-parse", "v1.0.0")
	stop := make(chan struct{})
	slow := serveTest(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	})
	t.Cleanup(func() { close(stop) })
	closed := closedServer(t)
	for name, tc := range map[string]struct {
		remote  string
		chart   release.Chart
		timeout bool
	}{
		"git missing":  {"file:///nonexistent/demo", release.Chart{Source: "git", ResolvedCommit: commit}, false},
		"git closed":   {closed + "/demo.git", release.Chart{Source: "git", ResolvedCommit: commit}, false},
		"git timeout":  {slow + "/demo.git", release.Chart{Source: "git", ResolvedCommit: commit}, true},
		"repo closed":  {"", release.Chart{Source: "repo", RepoURL: closed}, false},
		"repo timeout": {"", release.Chart{Source: "repo", RepoURL: slow}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.remote != "" {
				f.setRemote(tc.remote)
			}
			if tc.timeout {
				original := versionQueryTimeout
				versionQueryTimeout = 100 * time.Millisecond
				t.Cleanup(func() { versionQueryTimeout = original })
			}
			p := recordedProject(t, tc.chart)
			newFakeDocker(t)
			out, err := p.root("status", "--check-updates")
			require.ErrorContains(t, err, "cannot check for updates")
			assert.Contains(t, out, installedInfo+"Update check failed: ")
			assert.True(t, strings.HasSuffix(out, "\n\n"+containerTable), out)
			assert.NotContains(t, out, "Up to date")
			assert.NotContains(t, out, "Latest version")
			if tc.timeout {
				assert.Contains(t, out, "Update check failed: timed out after 100ms: ")
			}

			newBrokenDocker(t)
			out, err = p.root("status", "--check-updates")
			require.ErrorContains(t, err, "cannot check for updates")
			require.ErrorContains(t, err, "daemon is broken")
			assert.Contains(t, out, installedInfo+"Update check failed: ")
		})
	}
}

func TestStatusFlagsRequireCheck(t *testing.T) {
	for _, args := range [][]string{{"--devel"}, {"--username", "u"}, {"-u", "u"}, {"--password", "p"}, {"--private-key", "k"}} {
		out, err := newTestProject(t).root(append([]string{"status"}, args...)...)
		name := args[0]
		if name == "-u" {
			name = "--username"
		}
		require.EqualError(t, err, name+" requires --check-updates")
		assert.Empty(t, out)
	}
}

func TestStatusLocalChart(t *testing.T) {
	newFakeDocker(t)
	chart := teaTestChart(t)
	p := newTestProject(t).installed(chart, "v1")
	p.checkUpdates(upToDate("0.1.0"))
	for _, version := range []string{"0.2.0", "0.2.0-rc.1"} {
		addChartFile(t, chart, "Chart.yaml", demoMetadata(version))
		p.checkUpdates("Latest version: " + version + "\nUpdate available: 0.1.0 -> " + version + ", run `teachart upgrade`\n")
	}
	p.mustRun(newUpgradeCmd)
	p.checkUpdates(upToDate("0.2.0-rc.1"))
	addChartFile(t, chart, "Chart.yaml", demoMetadata("0.1.0"))
	p.checkUpdates(upToDate("0.1.0"))

	// A --dir source stays local whatever kind is recorded.
	recordedProject(t, release.Chart{Source: "git", Dir: true, Ref: chart, ResolvedCommit: strings.Repeat("a", 40)}).
		checkUpdates("Latest version: 0.1.0\nUpdate available: 0.0.1 -> 0.1.0, run `teachart upgrade`\n")
}

func TestStatusWithoutCheck(t *testing.T) {
	s := newIndexServer(t, "9.0.0")
	f := newTaggedRepo(t, "v9.0.0")
	f.setRemote(s.url + "/demo.git")
	newFakeDocker(t)
	for name, tc := range map[string]struct {
		chart        release.Chart
		source, last string
	}{
		"repo": {release.Chart{Source: "repo", RepoURL: s.url, Version: "latest"}, "demo\nRepository: " + s.url, ""},
		"git":  {release.Chart{Source: "git", Version: "latest", ResolvedCommit: "abc"}, "demo", "Resolved commit: abc\n"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := recordedProject(t, tc.chart).root("status")
			require.NoError(t, err)
			assert.Equal(t, "Project: demo\nChart: demo (teachart)\nSource: "+tc.source+
				"\nRequested version: latest\nChart version: 0.0.1\nApp version: \n"+tc.last+
				"Revision: 1\n"+installedInfo+"\n"+containerTable, out)
		})
	}
	assert.Zero(t, s.requests.Load())
}

func TestStatusV010Record(t *testing.T) {
	const record = `{"schemaVersion":1,"project":"demo","revision":1,"installedAt":"2026-01-02T03:04:05Z","updatedAt":"2026-01-02T03:04:05Z",` +
		`"chart":{"ref":"demo","dir":false,"source":"%SOURCE%","repoURL":"%URL%","chartType":"auto","detectedType":"teachart","version":"latest","commit":"",` +
		`"resolvedCommit":"%COMMIT%","name":"demo","chartVersion":"1.0.0","appVersion":""},` +
		`"helm":{"namespace":"default","kubeVersion":"","publishAll":false,"strict":false},"services":null,"values":{}}` + "\n"
	f := newTaggedRepo(t, "1.0.0", "1.1.0")
	s := newIndexServer(t, "1.0.0", "1.1.0")
	newFakeDocker(t)
	for source, values := range map[string][2]string{"git": {"", f.git("rev-parse", "1.0.0")}, "repo": {s.url, ""}} {
		t.Run(source, func(t *testing.T) {
			p := newTestProject(t)
			content := strings.NewReplacer("%SOURCE%", source, "%URL%", values[0], "%COMMIT%", values[1]).Replace(record)
			require.NoError(t, os.MkdirAll(p.path(), 0o700))
			require.NoError(t, os.WriteFile(release.Path(p.path()), []byte(content), 0o600))
			p.checkUpdates(updateTo("1.0.0", "1.1.0"))
			after, err := os.ReadFile(release.Path(p.path()))
			require.NoError(t, err)
			assert.Equal(t, content, string(after))
		})
	}
}

func TestStatusMissingSource(t *testing.T) {
	newFakeDocker(t)
	t.Run("no record", func(t *testing.T) {
		s := newIndexServer(t, "1.0.0")
		p := newTestProject(t)
		_, want := p.root("status")
		out, err := p.root("status", "--check-updates")
		require.ErrorIs(t, err, release.ErrNotFound)
		assert.EqualError(t, err, want.Error())
		assert.Empty(t, out)
		assert.Zero(t, s.requests.Load())
	})
	missing := filepath.Join(t.TempDir(), "missing")
	newRepoFixture(t, "main")
	for name, tc := range map[string]struct {
		chart release.Chart
		want  string
	}{
		"git":   {release.Chart{Source: "git", ResolvedCommit: strings.Repeat("a", 40)}, "repo `demo` does not exist"},
		"local": {release.Chart{Source: "local", Ref: missing}, missing},
		"dir":   {release.Chart{Source: "local", Dir: true, Ref: missing}, missing},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := recordedProject(t, tc.chart).root("status", "--check-updates")
			var checkErr *updateCheckError
			require.ErrorAs(t, err, &checkErr)
			assert.ErrorContains(t, checkErr.cause, tc.want)
			_, reason, _ := strings.Cut(out, "Update check failed: ")
			assert.Contains(t, reason, tc.want)
			assert.Contains(t, reason, containerTable)
		})
	}
}

func TestStatusSameNameDirectory(t *testing.T) {
	f := newTaggedRepo(t, "1.0.0", "1.1.0")
	s := newIndexServer(t, "1.0.0", "1.1.0")
	newFakeDocker(t)
	for name, chart := range map[string]release.Chart{
		"git":  {Source: "git", ResolvedCommit: f.git("rev-parse", "1.0.0")},
		"repo": {Source: "repo", RepoURL: s.url, ChartVersion: "1.0.0"},
	} {
		t.Run(name, func(t *testing.T) {
			p := recordedProject(t, chart)
			t.Chdir(p.global.ProjectDir)
			addChartFile(t, "demo", "Chart.yaml", "name: same-named\nversion: 9.9.9\n")
			p.checkUpdates(updateTo("1.0.0", "1.1.0"))
		})
	}
}

func TestStatusOnlyPrerelease(t *testing.T) {
	f := newTaggedRepo(t, "1.0.0-rc.1", "1.0.0-rc.2")
	s := newIndexServer(t, "1.0.0-rc.1", "1.0.0-rc.2")
	newFakeDocker(t)
	recordedProject(t, release.Chart{Source: "git", ResolvedCommit: f.git("rev-parse", "1.0.0-rc.1")}).
		checkUpdates(updateTo("1.0.0-rc.1", "1.0.0-rc.2"))
	p := recordedProject(t, release.Chart{Source: "repo", RepoURL: s.url, ChartVersion: "1.0.0-rc.1"})
	p.checkUpdates(cannotTell + "the source has no stable version. use --devel to include pre-releases\n")
	p.checkUpdates(updateTo("1.0.0-rc.1", "1.0.0-rc.2"), "--devel")
}
