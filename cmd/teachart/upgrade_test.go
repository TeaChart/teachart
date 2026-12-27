// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
	"helm.sh/helm/v3/pkg/repo"
)

func upgradeOptionsForTest(t *testing.T, r *release.Release, args ...string) *installOptions {
	t.Helper()
	opts := newInstallOptions(options.NewGlobalOptions(app.DefaultRepoDir))
	cmd := &cobra.Command{}
	addUpgradeFlags(cmd, opts)
	require.NoError(t, cmd.ParseFlags(args))
	require.NoError(t, opts.applyRelease(cmd.Flags(), cmd.Flags().Args(), r))
	return opts
}

func prepareReplicaRelease(t *testing.T, previous *release.Release, services []string, values ...string) (*release.Release, []string, string, error) {
	t.Helper()
	g := &options.GlobalOptions{ProjectDir: t.TempDir(), ProjectName: "demo", TempDirName: "rendered"}
	opts := newInstallOptions(g)
	if previous == nil {
		addHelmFlags((&cobra.Command{}).Flags(), opts.helm)
		opts.Dir = "testdata/upgrade-replicas"
		opts.services = services
	} else {
		opts = upgradeOptionsForTest(t, previous, services...)
		opts.GlobalOptions = g
	}
	opts.values.Values = values
	chart, err := resolveChart(t.Context(), g, opts.ChartOptions, opts.helm, nil, "", "")
	require.NoError(t, err)
	chart.values, err = opts.userValues(chart.chartType, previous)
	require.NoError(t, err)
	cmd := &cobra.Command{}
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	_, err = prepareHelm(cmd, chart, opts)
	if err != nil {
		return nil, nil, stderr.String(), err
	}
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	location.Name, location.ChartVersion = chart.metadata.Name, chart.metadata.Version
	record := opts.newRelease(location, chart.values, previous, (&release.History{}).NextRevision(previous), time.Now())
	require.NoError(t, release.Write(g.GetTempDir(), record))
	loaded, err := release.Read(g.GetTempDir())
	require.NoError(t, err)
	return loaded, opts.services, stderr.String(), nil
}

func TestUpgradeReplicaSelection(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		before, after            string
		recorded, explicit, want []string
		missing                  string
	}{
		{"expand", "count=1", "count=2", []string{"db", "web-api"}, nil, []string{"db-0", "db-1", "web-api-0", "web-api-1"}, ""},
		{"collapse", "count=2", "count=1", []string{"db-0", "db-1", "web-api-1"}, nil, []string{"db", "web-api"}, ""},
		{"keep ordinal", "count=2", "count=3", []string{"db-1", "web-api-0"}, nil, []string{"db-1", "web-api-0"}, ""},
		{"missing ordinal", "count=3", "count=2", []string{"db-2"}, nil, nil, "db-2"},
		{"numeric workload suffix", "deployment=api-2", "deployment=api", []string{"api-2"}, nil, nil, "api-2"},
		{"multi-container expand", "count=1", "count=2", []string{"cache-server"}, nil, []string{"cache-0-server", "cache-1-server"}, ""},
		{"multi-container collapse", "count=2", "count=1", []string{"cache-1-server"}, nil, []string{"cache-server"}, ""},
		{"init container", "count=1", "count=2", []string{"db-init-prepare"}, nil, []string{"db-0-init-prepare", "db-1-init-prepare"}, ""},
		{"same name deployment", "deployment=db", "count=2", []string{"db"}, nil, []string{"db-0", "db-1"}, ""},
		{"same name statefulset", "deployment=db", "count=2", []string{"db-statefulset"}, nil, []string{"db-0-statefulset", "db-1-statefulset"}, ""},
		{"reused name", "database=db", "database=new,deployment=db", []string{"db"}, nil, nil, "db"},
		{"explicit selection", "count=1", "count=2", []string{"db"}, []string{"db-1"}, []string{"db-1"}, ""},
		{"all services", "count=1", "count=2", nil, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _, err := prepareReplicaRelease(t, nil, tc.recorded, tc.before)
			require.NoError(t, err)
			require.Len(t, r.ServiceIdentities, len(tc.recorded))
			for _, name := range tc.recorded {
				require.Contains(t, r.ServiceIdentities, name)
			}
			next, selected, stderr, err := prepareReplicaRelease(t, r, tc.explicit, tc.after)
			if tc.missing != "" {
				require.ErrorContains(t, err, "no such service: "+tc.missing)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, selected)
			require.Equal(t, tc.recorded, next.Services)
			require.Equal(t, r.ServiceIdentities, next.ServiceIdentities)
			if tc.explicit != nil || slices.Equal(tc.recorded, selected) {
				require.NotContains(t, stderr, "remapped")
			} else {
				require.Equal(t, 1, strings.Count(stderr, "remapped"))
				require.Contains(t, stderr, "NOTICE: remapped recorded service selection from "+strings.Join(tc.recorded, ", ")+" to "+strings.Join(selected, ", ")+"\n")
			}
		})
	}
}

func TestUpgradeLegacySelection(t *testing.T) {
	r, _, _, err := prepareReplicaRelease(t, nil, []string{"api-2"}, "deployment=api-2")
	require.NoError(t, err)
	r.ServiceIdentities, r.VolumeOwners = nil, nil
	_, _, _, err = prepareReplicaRelease(t, r, nil, "deployment=api")
	require.ErrorContains(t, err, "no such service: api-2")
	_, _, _, err = prepareReplicaRelease(t, r, nil, "count=2")
	require.ErrorContains(t, err, "no such service: api-2")
	next, selected, stderr, err := prepareReplicaRelease(t, r, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"api-2"}, selected)
	require.NotContains(t, stderr, "remapped")
	require.Contains(t, next.ServiceIdentities, "api-2")
}

func TestUpgradeRestoresSelectedOrdinal(t *testing.T) {
	r, _, _, err := prepareReplicaRelease(t, nil, []string{"cache-1-server"}, "count=2")
	require.NoError(t, err)
	single, selected, _, err := prepareReplicaRelease(t, r, nil, "count=1")
	require.NoError(t, err)
	require.Equal(t, []string{"cache-server"}, selected)
	_, selected, _, err = prepareReplicaRelease(t, single, nil, "count=3")
	require.NoError(t, err)
	require.Equal(t, []string{"cache-1-server"}, selected)
}

func TestUpgradeVolumeOwnership(t *testing.T) {
	first, _, _, err := prepareReplicaRelease(t, nil, nil, "database=alpha")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"data": "default/StatefulSet/alpha/0/data"}, first.VolumeOwners)
	second, _, _, err := prepareReplicaRelease(t, first, []string{"beta"}, "database=beta")
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"data":      "default/StatefulSet/alpha/0/data",
		"data-beta": "default/StatefulSet/beta/0/data",
	}, second.VolumeOwners)
	restored, _, _, err := prepareReplicaRelease(t, second, nil, "database=alpha")
	require.NoError(t, err)
	require.Equal(t, second.VolumeOwners, restored.VolumeOwners)
	fresh, _, _, err := prepareReplicaRelease(t, nil, nil, "database=beta")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"data": second.VolumeOwners["data-beta"]}, fresh.VolumeOwners)
}

func TestUpgradeKeepsWholeClaimVolumes(t *testing.T) {
	chart := writePackageChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"values.yaml": "subPath: \"\"\nnames: [db]\n",
		"templates/all.yaml": `{{- range .Values.names }}
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: {{ . }}}
spec:
  serviceName: peers
  template:
    spec:
      containers: [{name: main, image: postgres, volumeMounts: [{name: {{ . }}, mountPath: /data, subPath: "{{ $.Values.subPath }}"}]}]
  volumeClaimTemplates: [{metadata: {name: {{ . }}}, spec: {accessModes: [ReadWriteOnce]}}]
---
{{- end }}
`,
	})
	const warning = "WARNING: skipped subPath pg of volume claim template db in StatefulSet db: the whole volume is mounted instead"
	requireSubPaths := func(t *testing.T, p *testProject, want map[string]string, recorded map[string][]string) {
		t.Helper()
		for service, subPath := range want {
			mounts := p.client.project.Services[service].Volumes
			require.Len(t, mounts, 1)
			got := ""
			if mounts[0].Volume != nil {
				got = mounts[0].Volume.Subpath
			}
			assert.Equal(t, subPath, got, service)
		}
		assert.Equal(t, recorded, p.record().SubPathVolumes)
		assert.Equal(t, 1, p.record().SchemaVersion)
	}

	t.Run("old record", func(t *testing.T) {
		// Without a subPath, the record is the same as that of a version that ignores subPaths.
		p := newTestProject(t)
		p.mustRun(newInstallCmd, "--dir", chart)
		raw, err := os.ReadFile(release.Path(p.path()))
		require.NoError(t, err)
		require.NotContains(t, string(raw), "subPathVolumes")

		require.ErrorContains(t, p.requireUnchanged(newUpgradeCmd, "--set", "subPath=pg", "--strict"), "skipped subPath pg")
		_, stderr := p.mustRun(newUpgradeCmd, "--set", "subPath=pg,names={db,extra}")
		assert.Equal(t, 1, strings.Count(stderr, warning))
		assert.Contains(t, stderr, "README")
		assert.NotContains(t, stderr, "StatefulSet extra")
		requireSubPaths(t, p, map[string]string{"db": "", "extra": "pg"}, map[string][]string{"extra": {"pg"}})
		_, stderr = p.mustRun(newUpgradeCmd)
		assert.Contains(t, stderr, warning)
		requireSubPaths(t, p, map[string]string{"db": "", "extra": "pg"}, map[string][]string{"extra": {"pg"}})

		p.mustRun(newRollbackCmd, "1")
		requireSubPaths(t, p, map[string]string{"db": ""}, map[string][]string{"extra": {"pg"}})
		p.mustRun(newUpgradeCmd, "--set", "subPath=pg,names={db,extra}")
		requireSubPaths(t, p, map[string]string{"db": "", "extra": "pg"}, map[string][]string{"extra": {"pg"}})
	})

	guard := func(p *testProject, service string) string {
		_, script, _ := strings.Cut(p.client.project.Services[service+"-volume-permissions"].Command[2], "\nguard ")
		call, _, _ := strings.Cut(script, "\n")
		return call
	}

	t.Run("new install", func(t *testing.T) {
		p := newTestProject(t)
		_, stderr := p.mustRun(newInstallCmd, "--dir", chart, "--set", "subPath=pg", "--strict")
		assert.NotContains(t, stderr, "subPath")
		requireSubPaths(t, p, map[string]string{"db": "pg"}, map[string][]string{"db": {"pg"}})
		installed := p.client.project.Services
		assert.Equal(t, "demo", *installed["db-volume-permissions"].Environment["COMPOSE_PROJECT_NAME"])
		p.mustRun(newUpgradeCmd)
		assert.Equal(t, installed["db-volume-permissions"].Command, p.client.project.Services["db-volume-permissions"].Command)

		both := map[string][]string{"db": {"other", "pg"}}
		for range 2 {
			p.mustRun(newUpgradeCmd, "--set", "subPath=other")
			requireSubPaths(t, p, map[string]string{"db": "other"}, both)
			assert.Equal(t, "'db' /teachart-volumes/0 'other' 'pg'", guard(p, "db"))
		}
		p.mustRun(newRollbackCmd, "1")
		requireSubPaths(t, p, map[string]string{"db": "pg"}, both)
	})

	t.Run("partial install", func(t *testing.T) {
		for name, args := range map[string][]string{"selection": {"db"}, "no start": {"--no-start"}} {
			p := newTestProject(t)
			p.mustRun(newInstallCmd, append([]string{"--dir", chart, "--set", "subPath=pg,names={db,extra}"}, args...)...)
			p.mustRun(newUpgradeCmd, "db", "extra")
			assert.Equal(t, "'extra' /teachart-volumes/0 'pg'", guard(p, "extra"), name)
		}
	})
}

func TestMergeSubPathVolumes(t *testing.T) {
	target := &release.Release{
		VolumeOwners:   map[string]string{"whole": "a", "sub": "b", "reused": "d"},
		SubPathVolumes: map[string][]string{"sub": {"pg"}, "reused": {"x"}},
	}
	current := &release.Release{
		VolumeOwners:   map[string]string{"whole": "a", "sub": "b", "added": "c", "renamed": "b", "reused": "e"},
		SubPathVolumes: map[string][]string{"added": {"y"}, "renamed": {"z"}, "whole": {"z"}, "sub": {"a", "pg"}, "reused": {"z"}},
	}
	owners := mergeVolumeOwners(target.VolumeOwners, current.VolumeOwners)
	assert.Equal(t, map[string][]string{"added": {"y"}, "reused": {"x"}, "sub": {"a", "pg"}}, mergeSubPathVolumes(target, current, owners))
	assert.Equal(t, map[string][]string{"sub": {"pg"}, "reused": {"x"}}, target.SubPathVolumes)
}

func TestUpgradeReleaseOptions(t *testing.T) {
	r := &release.Release{
		Chart:       release.Chart{Ref: "demo", Source: "git", ChartType: "auto", Version: "latest"},
		Helm:        release.Helm{Namespace: "ns", KubeVersion: "1.30.0", Strict: true, PublishAll: true},
		Services:    []string{"web", "db"},
		Revision:    4,
		InstalledAt: time.Unix(10, 0),
	}
	opts := upgradeOptionsForTest(t, r)
	assert.Equal(t, r.Chart.RepoURL, opts.URL)
	assert.Equal(t, "auto", opts.helm.chartType)
	assert.Equal(t, "latest", opts.Version)
	assert.Equal(t, r.Services, opts.services)
	assert.True(t, opts.removeOrphans)
	now := time.Unix(20, 0)
	revision := (&release.History{}).NextRevision(r)
	assert.Equal(t, r.Helm, opts.newRelease(r.Chart, nil, r, revision, now).Helm)

	opts = upgradeOptionsForTest(t, r, "--commit", "abc123", "--publish-all=false", "--strict=false", "--namespace=default", "--kube-version=", "--remove-orphans=false", "web", "web")
	assert.Equal(t, "abc123", opts.Commit)
	assert.Empty(t, opts.Version)
	assert.False(t, opts.removeOrphans)
	assert.Equal(t, []string{"web"}, opts.services)
	next := opts.newRelease(r.Chart, nil, r, revision, now)
	assert.Equal(t, release.Helm{Namespace: "default"}, next.Helm)
	assert.Equal(t, []string{"web", "db"}, next.Services)
	assert.Equal(t, 5, next.Revision)
	assert.Equal(t, r.InstalledAt, next.InstalledAt)
	assert.Equal(t, now, next.UpdatedAt)

	r.Chart = release.Chart{Source: "git", Commit: "abc123"}
	assert.Equal(t, "abc123", upgradeOptionsForTest(t, r).Commit)
	opts = upgradeOptionsForTest(t, r, "-v", "1.2.3")
	assert.Empty(t, opts.Commit)
	assert.Equal(t, "1.2.3", opts.Version)
	opts = upgradeOptionsForTest(t, r, "-v", "1.2.3", "--commit", "def456")
	assert.Empty(t, opts.Version)
	assert.Equal(t, "def456", opts.Commit)
}

func demoMetadata(version string) string {
	return "name: demo\nversion: " + version + "\n"
}

// publish tags a new version of the chart without updating the added repo.
func (f *repoFixture) publish(version string) string {
	f.t.Helper()
	commit := f.commit(demoMetadata(version))
	f.git("tag", version)
	return commit
}

// newDemoRepo adds a git repo named demo with version 0.1.0 of teaTestChart.
func newDemoRepo(t *testing.T) *repoFixture {
	t.Helper()
	f := newRepoFixture(t, "main")
	require.NoError(t, os.CopyFS(f.dir, os.DirFS(teaTestChart(t))))
	f.git("add", ".")
	f.publish("0.1.0")
	f.success("add", "demo", f.url)
	return f
}

func setHelmDirs(t *testing.T) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("HELM_REPOSITORY_CACHE", cache)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(cache, "repositories.yaml"))
}

// newDemoHelmRepository serves version 0.1.0 of teaTestChart.
func newDemoHelmRepository(t *testing.T) (url string, publish func(version string)) {
	t.Helper()
	setHelmDirs(t)
	chart, repository := teaTestChart(t), t.TempDir()
	publish = func(version string) {
		t.Helper()
		addChartFile(t, chart, "Chart.yaml", demoMetadata(version))
		_, err := helmchart.Package(chart, repository)
		require.NoError(t, err)
		index, err := repo.IndexDirectory(repository, "")
		require.NoError(t, err)
		require.NoError(t, index.WriteFile(filepath.Join(repository, "index.yaml"), 0644))
	}
	publish("0.1.0")
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	t.Cleanup(server.Close)
	return server.URL, publish
}

func TestUpgradeIgnoresPathNamedLikeChart(t *testing.T) {
	sources := map[string]func(*testing.T) (install []string, publish func(version string)){
		"git": func(t *testing.T) ([]string, func(string)) {
			f := newDemoRepo(t)
			return []string{"demo"}, func(version string) {
				f.publish(version)
				f.success("update", "demo")
			}
		},
		"repo": func(t *testing.T) ([]string, func(string)) {
			url, publish := newDemoHelmRepository(t)
			return []string{"demo", "--repo", url}, publish
		},
	}
	paths := map[string]func(*testing.T){
		"data directory":  func(t *testing.T) { addChartFile(t, "demo", "data/app.db", "same-named") },
		"empty directory": func(t *testing.T) { require.NoError(t, os.Mkdir("demo", 0o755)) },
		"file":            func(t *testing.T) { require.NoError(t, os.WriteFile("demo", []byte("same-named"), 0o644)) },
		"chart": func(t *testing.T) {
			addChartFile(t, "demo", "Chart.yaml", "name: same-named\nversion: 9.9.9\n")
			addChartFile(t, "demo", "templates/compose.yaml", "services: {same-named: {image: busybox}}\n")
		},
	}
	for source, setup := range sources {
		for path, create := range paths {
			t.Run(source+"/"+path, func(t *testing.T) {
				install, publish := setup(t)
				p := newTestProject(t)
				t.Chdir(p.global.ProjectDir)
				p.mustRun(newInstallCmd, install...)
				want := p.record().Chart
				require.Equal(t, source, want.Source)
				require.Equal(t, "demo", want.Ref)
				require.Equal(t, "0.1.0", want.ChartVersion)

				create(t)
				publish("0.2.0")
				stdout, _ := p.preview("--set", "message=v2")
				assert.Contains(t, stdout, "Comparing revision 1 (demo 0.1.0) with demo 0.2.0\n")
				assert.Regexp(t, `(?m)^\+.*v2`, stdout)
				assert.NotContains(t, stdout, "same-named")

				requireUpgraded := func(version string) {
					t.Helper()
					got := p.record().Chart
					want.ChartVersion, want.ResolvedCommit = version, got.ResolvedCommit
					require.Equal(t, want, got)
					p.requireMessage("v2")
					require.NotContains(t, fmt.Sprint(p.generated()), "same-named")
				}
				p.upgrade("v2")
				requireUpgraded("0.2.0")
				p.mustRun(newUpgradeCmd)
				requireUpgraded("0.2.0")

				stdout, _ = p.preview("--version", "0.1.0")
				assert.Contains(t, stdout, "with demo 0.1.0\n")
				p.mustRun(newUpgradeCmd, "--version", "0.1.0")
				want.Version = "0.1.0"
				requireUpgraded("0.1.0")
			})
		}
	}
}

func TestUpgradeCommitIgnoresPathNamedLikeChart(t *testing.T) {
	f := newDemoRepo(t)
	first := f.git("rev-parse", "HEAD")
	second := f.publish("0.2.0")
	f.success("update", "demo")
	p := newTestProject(t)
	t.Chdir(p.global.ProjectDir)
	p.mustRun(newInstallCmd, "demo")
	require.Equal(t, second, p.record().Chart.ResolvedCommit)
	require.NoError(t, os.Mkdir("demo", 0o755))

	stdout, _ := p.preview("--commit", first)
	assert.Contains(t, stdout, "Comparing revision 1 (demo 0.2.0) with demo 0.1.0\n")
	p.mustRun(newUpgradeCmd, "--commit", first)
	got := p.record().Chart
	assert.Equal(t, "git", got.Source)
	assert.Equal(t, first, got.Commit)
	assert.Equal(t, first, got.ResolvedCommit)
	assert.Equal(t, "0.1.0", got.ChartVersion)
}

func TestUpgradeNeverSwitchesSource(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
		before, after      func(*testing.T, *repoFixture)
	}{
		{
			name: "removed repo with a directory of the same name", source: "git",
			want: "repo `demo` does not exist. use `repo add`",
			after: func(t *testing.T, f *repoFixture) {
				require.NoError(t, os.CopyFS("demo", os.DirFS(teaTestChart(t))))
				f.success("remove", "demo")
			},
		},
		{
			name: "deleted local chart with a repo of the same name", source: "local",
			want: "chart source changed: recorded local",
			before: func(t *testing.T, _ *repoFixture) {
				require.NoError(t, os.CopyFS("demo", os.DirFS(teaTestChart(t))))
			},
			after: func(t *testing.T, _ *repoFixture) { require.NoError(t, os.RemoveAll("demo")) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDemoRepo(t)
			p := newTestProject(t)
			t.Chdir(p.global.ProjectDir)
			if tc.before != nil {
				tc.before(t, f)
			}
			p.mustRun(newInstallCmd, "demo")
			require.Equal(t, tc.source, p.record().Chart.Source)
			tc.after(t, f)
			err := p.previewError()
			require.ErrorContains(t, err, tc.want)
			require.EqualError(t, p.requireUnchanged(newUpgradeCmd), err.Error())
		})
	}
}

func TestUpgradeResolvesRecordedOCISource(t *testing.T) {
	const ref = "oci://127.0.0.1:1/charts/demo"
	setHelmDirs(t)
	t.Chdir(t.TempDir())
	// Windows paths cannot contain the colons of an OCI reference.
	if runtime.GOOS != "windows" {
		require.NoError(t, os.MkdirAll(filepath.Clean(ref), 0o755))
		require.DirExists(t, ref)
	}
	chart := release.Chart{Ref: ref, Name: "demo", Source: "oci", ChartType: "auto", Version: "1.2.3"}
	checkRejectedUpgrade(t, chart, `cannot fetch chart "`+ref+`" (version "1.2.3")`)
}

func TestUpgradeReleaseRejectsNonGitCommit(t *testing.T) {
	for _, source := range []string{"local", "repo", "oci"} {
		t.Run(source, func(t *testing.T) {
			chart := release.Chart{Ref: "demo", Name: "demo", Source: source, ChartType: "auto", Version: "1.2.3"}
			switch source {
			case "local":
				chart.Ref = t.TempDir()
			case "repo":
				chart.RepoURL = "https://example.org/charts"
			case "oci":
				chart.Ref = "oci://example.org/charts/demo"
			}
			checkRejectedUpgrade(t, chart, "--commit requires a git chart source", "--commit", "abc123")
		})
	}
}

func checkRejectedUpgrade(t *testing.T, chart release.Chart, message string, args ...string) {
	t.Helper()
	project := t.TempDir()
	dir := filepath.Join(project, app.DefaultTempDirName)
	chart.ChartVersion = "1.0.0"
	chart.DetectedType = "teachart"
	now := time.Now()
	r := &release.Release{Project: "demo", Revision: 3, Chart: chart, InstalledAt: now, UpdatedAt: now}
	require.NoError(t, release.Write(dir, r))
	before, err := os.ReadFile(release.Path(dir))
	require.NoError(t, err)
	_, err = executeRoot(t, append([]string{"upgrade", "--project-directory", project}, args...)...)
	require.ErrorContains(t, err, message)
	after, err := os.ReadFile(release.Path(dir))
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestInstallReleaseRepoURL(t *testing.T) {
	const raw = "https://sample-user:sample-password@example.org:8443/charts?access_token=sample-token#sample-fragment"
	const clean = "https://example.org:8443/charts?access_token=sample-token#sample-fragment"
	opts := newInstallOptions(&options.GlobalOptions{ProjectName: "demo"})
	opts.helm.chartType = "auto"
	chart := &resolvedChart{source: helmchart.Source{Ref: "demo", RepoURL: raw}, kind: helmchart.SourceRepo, chartType: helmchart.TypeHelm}
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	location.Name = "demo"
	location.ChartVersion = "1.0.0"
	dir := t.TempDir()
	require.NoError(t, release.Write(dir, opts.newRelease(location, nil, nil, 1, time.Now())))
	r, err := release.Read(dir)
	require.NoError(t, err)
	assert.Equal(t, clean, r.Chart.RepoURL)
	r.Chart.RepoURL = raw
	assert.Contains(t, releaseStatus(r), "Repository: https://example.org:8443/charts\n")
	assert.NotContains(t, releaseStatus(r), "sample-")
	upgrade := upgradeOptionsForTest(t, r, "-u", "new-user", "--password", "new-password")
	assert.Equal(t, clean, upgrade.URL)
	assert.Equal(t, "new-user", upgrade.UserName)
	assert.Equal(t, "new-password", upgrade.Password)
}

func TestUpgradeReleaseValues(t *testing.T) {
	r := &release.Release{Values: map[string]any{"app": map[string]any{"port": 3001, "enabled": true}}}
	opts := upgradeOptionsForTest(t, r, "--set", "app.enabled=false")
	merged, err := opts.userValues(helmchart.TypeTeaChart, r)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"app": map[string]any{"port": 3001, "enabled": false}}, merged)
	opts = upgradeOptionsForTest(t, r, "--reset-values", "--set-string", "app.port=3002")
	merged, err = opts.userValues(helmchart.TypeHelm, r)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"app": map[string]any{"port": "3002"}}, merged)
}

func TestInstallReleaseHelm(t *testing.T) {
	g := &options.GlobalOptions{ProjectDir: t.TempDir(), ProjectName: "demo", TempDirName: "custom"}
	opts := newInstallOptions(g)
	opts.Dir, opts.Version = helmChartDir, "latest"
	addHelmFlags((&cobra.Command{}).Flags(), opts.helm)
	opts.UserName, opts.Password, opts.PrivateKey = "sample-user", "sample-password", "sample-key"
	opts.values.Values = []string{"web.service.nodePort=30081"}
	opts.services = []string{"web"}
	chart, err := resolveChart(t.Context(), g, opts.ChartOptions, opts.helm, nil, "", "")
	require.NoError(t, err)
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	assert.True(t, location.Dir)
	assert.True(t, filepath.IsAbs(location.Ref))
	assert.Equal(t, "local", location.Source)
	assert.Equal(t, "helm", location.DetectedType)
	chart.values, err = opts.userValues(chart.chartType, nil)
	require.NoError(t, err)
	dir := g.GetTempDir()
	previous := opts.newRelease(location, nil, nil, 7, time.Now())
	previous.Chart.Name, previous.Chart.ChartVersion = "helm-chart", "0.1.0"
	require.NoError(t, release.Write(dir, previous))
	stale := filepath.Join(dir, "stale")
	require.NoError(t, os.WriteFile(stale, nil, 0600))
	prepare := func() *renderedProject {
		project, err := prepareHelm(&cobra.Command{}, chart, opts)
		require.NoError(t, err)
		require.NoError(t, writeGenerated(dir, &release.HistoryEntry{Release: release.Release{Chart: location}, Files: project.files}))
		return project
	}
	assert.Contains(t, prepare().notes, "installed")
	assert.Equal(t, "helm-chart", chart.metadata.Name)
	assert.Equal(t, "0.1.0", chart.metadata.Version)
	assert.FileExists(t, stale, "containers may still use it until they are replaced")
	mounted, err := os.Open(filepath.Join(dir, "files"))
	require.NoError(t, err)
	defer func() { _ = mounted.Close() }()
	prepare()
	entries, err := mounted.ReadDir(-1)
	require.NoError(t, err)
	assert.NotEmpty(t, entries, "a mounted directory is updated in place")
	data, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "30081")
	old, err := release.Read(dir)
	require.NoError(t, err)
	assert.Equal(t, 7, old.Revision)
	r := roundTripInstallRelease(t, opts, location, chart)
	assert.Equal(t, 1, r.Revision)
	assert.Equal(t, r.InstalledAt, r.UpdatedAt)
	assert.Equal(t, "demo", r.Project)
	assert.Equal(t, []string{"web"}, r.Services)
	assert.Equal(t, map[string]any{"web": map[string]any{"service": map[string]any{"nodePort": int64(30081)}}}, r.Values)
	encoded, err := json.Marshal(r)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "sample-")
}

// fakeCompose loads the generated files like the real client, but starts nothing.
type fakeCompose struct {
	connectErr error
	up         func() error
	upErr      error
	services   []string
	oneOff     []string
	listErr    error

	ups            int
	options        compose.UpOptions
	selected       []string
	projectOptions *compose_cmd.ProjectOptions
	project        *types.Project

	runJob func(ctx context.Context, name string) (started bool, err error)
	// events lists the Jobs by their main services and the calls of Up in order.
	events     []string
	jobs       []*types.Project
	jobOptions compose.JobOptions
}

func (f *fakeCompose) connect(services []string, projectOptions *compose_cmd.ProjectOptions) (composeClient, error) {
	if f.connectErr != nil {
		return nil, f.connectErr
	}
	f.selected, f.projectOptions = services, projectOptions
	return f, nil
}

func (f *fakeCompose) load(ctx context.Context, configPaths, profiles []string) (*types.Project, error) {
	loader, err := cli.NewProjectOptions(configPaths,
		cli.WithWorkingDirectory(f.projectOptions.ProjectDir), cli.WithName(f.projectOptions.ProjectName), cli.WithResolvedPaths(true),
		cli.WithProfiles(profiles))
	if err != nil {
		return nil, err
	}
	return loader.LoadProject(ctx)
}

func (f *fakeCompose) RunJob(ctx context.Context, opts compose.JobOptions) (bool, error) {
	name := strings.Join(opts.Main, ",")
	f.events = append(f.events, "job "+name)
	f.jobOptions = opts
	project, err := f.load(ctx, f.projectOptions.ConfigPaths, []string{"*"})
	if err != nil {
		return false, err
	}
	project, err = compose.SelectJob(project, opts)
	if err != nil {
		return false, err
	}
	f.jobs = append(f.jobs, project)
	if f.runJob != nil {
		return f.runJob(ctx, name)
	}
	return true, nil
}

func (f *fakeCompose) loadUp(ctx context.Context, configPaths []string, opts compose.UpOptions) (*types.Project, error) {
	project, err := f.load(ctx, configPaths, strings.Split(os.Getenv("COMPOSE_PROFILES"), ","))
	if err != nil {
		return nil, err
	}
	if project, err = project.WithServicesEnabled(f.selected...); err != nil {
		return nil, err
	}
	if project, err = project.WithSelectedServices(f.selected); err != nil {
		return nil, err
	}
	return project, compose.PrepareUp(project, opts)
}

func (f *fakeCompose) CheckUp(ctx context.Context, configPaths []string, opts compose.UpOptions) error {
	_, err := f.loadUp(ctx, configPaths, opts)
	return err
}

func (f *fakeCompose) Up(ctx context.Context, opts compose.UpOptions) error {
	f.ups++
	f.events = append(f.events, "up")
	f.options = opts
	var err error
	if f.project, err = f.loadUp(ctx, f.projectOptions.ConfigPaths, opts); err != nil {
		return err
	}
	if f.up != nil {
		return f.up()
	}
	return f.upErr
}

func (f *fakeCompose) ContainerServices(_ context.Context, includeOneOff bool) ([]string, error) {
	if includeOneOff {
		return slices.Concat(f.services, f.oneOff), f.listErr
	}
	return f.services, f.listErr
}

func TestPruneAfterContainersAreReplaced(t *testing.T) {
	chartDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(chartDir, "templates"), 0755))
	for name, content := range map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"templates/all.yaml": `apiVersion: v1
kind: ConfigMap
metadata: {name: "conf-{{ .Values.conf }}"}
data: {app.conf: "x"}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: kept}
data:
  app.conf: "x"
  {{- if eq .Values.conf "old" }}
  dropped.conf: "x"
  {{- end }}
---
apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  containers: [{name: web, image: nginx, volumeMounts: [{name: conf, mountPath: /conf}, {name: kept, mountPath: /kept}]}]
  volumes: [{name: kept, configMap: {name: kept}}, {name: conf, configMap: {name: "conf-{{ .Values.conf }}"}}]
`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(chartDir, name), []byte(content), 0600))
	}
	upErr := errors.New("no such image")
	for name, tc := range map[string]struct {
		args    []string
		change  func(*fakeCompose)
		err     error
		pruned  bool
		warning string
	}{
		"success":           {pruned: true},
		"up fails":          {change: func(c *fakeCompose) { c.upErr = upErr }, err: upErr},
		"service selection": {args: []string{"web"}},
		"no recreate":       {args: []string{"--no-recreate"}},
		"no start":          {args: []string{"--no-start"}},
		"orphan":            {change: func(c *fakeCompose) { c.services = []string{"web", "removed"} }},
		"one-off":           {change: func(c *fakeCompose) { c.oneOff = []string{"web"} }},
		"prune fails": {change: func(c *fakeCompose) { c.listErr = errors.New("daemon is gone") },
			warning: "WARNING: stale files remain in"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTestProject(t)
			g, client := p.global, p.client
			files := filepath.Join(g.GetTempDir(), "files")
			client.services = []string{"web"}
			linked := convert.SymlinksSupported(g.ProjectDir)
			deploy := func(conf string, args ...string) (string, error) {
				client.up = func() error {
					if linked {
						want := []string{"..data", "app.conf"}
						if conf == "old" {
							want = append(want, "dropped.conf")
						}
						entries, err := os.ReadDir(filepath.Join(files, "configmap-kept"))
						require.NoError(t, err)
						var names []string
						for _, entry := range entries {
							names = append(names, entry.Name())
						}
						assert.Equal(t, want, names, "a container must not read a removed key")
					}
					assert.DirExists(t, filepath.Join(files, "configmap-conf-old"), "up replaces containers that still use it")
					return client.upErr
				}
				_, stderr, err := p.run(newInstallCmd, append([]string{"--dir", chartDir, "--set", "conf=" + conf}, args...)...)
				return stderr, err
			}
			history := func(revision string) string {
				return filepath.Join(release.HistoryPath(g.GetTempDir()), revision+".json")
			}
			_, err := deploy("old")
			require.NoError(t, err)
			before, err := os.ReadFile(release.Path(g.GetTempDir()))
			require.NoError(t, err)

			if tc.change != nil {
				tc.change(client)
			}
			stderr, err := deploy("new", tc.args...)
			assert.Equal(t, 2, client.ups)
			require.ErrorIs(t, err, tc.err)
			assert.Contains(t, stderr, tc.warning)
			assert.Equal(t, tc.warning != "", strings.Contains(stderr, "stale files remain"))
			assert.FileExists(t, filepath.Join(files, "configmap-conf-new", "app.conf"))
			if tc.pruned {
				assert.NoDirExists(t, filepath.Join(files, "configmap-conf-old"))
			} else {
				assert.FileExists(t, filepath.Join(files, "configmap-conf-old", "app.conf"))
			}
			assert.FileExists(t, history("1"))
			assert.FileExists(t, history("2"))
			after, err := os.ReadFile(release.Path(g.GetTempDir()))
			require.NoError(t, err)
			assert.Equal(t, tc.err != nil, bytes.Equal(before, after), "the record describes the last successful release")

			if !tc.pruned {
				client.services, client.oneOff, client.listErr, client.upErr = []string{"web"}, nil, nil, nil
				_, err = deploy("new")
				require.NoError(t, err)
				assert.FileExists(t, history("1"))
				assert.FileExists(t, history("3"))
				assert.NoDirExists(t, filepath.Join(files, "configmap-conf-old"))
				assert.FileExists(t, filepath.Join(files, "configmap-conf-new", "app.conf"))
			}
			assert.FileExists(t, release.Path(g.GetTempDir()))
		})
	}
}

func roundTripInstallRelease(t *testing.T, opts *installOptions, location release.Chart, chart *resolvedChart) *release.Release {
	t.Helper()
	location.Name = chart.metadata.Name
	location.ChartVersion = chart.metadata.Version
	location.AppVersion = chart.metadata.AppVersion
	history, err := release.LoadHistory(opts.GetTempDir())
	require.NoError(t, err)
	current, _ := release.Read(opts.GetTempDir())
	r := opts.newRelease(location, chart.values, nil, history.NextInstallRevision(current), time.Now())
	require.NoError(t, release.Write(opts.GetTempDir(), r))
	got, err := release.Read(opts.GetTempDir())
	require.NoError(t, err)
	assert.Equal(t, "auto", got.Chart.ChartType)
	assert.Equal(t, "local", got.Chart.Source)
	assert.True(t, got.Chart.Dir)
	assert.Equal(t, location, got.Chart)
	return got
}

func TestUpgradeReleasePreservedOnFailure(t *testing.T) {
	chart := newLintChart(t, release.FileName, "conflict")
	checkRejectedUpgrade(t, release.Chart{Dir: true, Ref: chart, ChartType: "auto", Source: "local", Name: "demo"}, "conflicts with the release record")
}

func TestUpgradeReleaseTeaChart(t *testing.T) {
	chartDir := newLintChart(t, "compose.yaml", "services:\n  web:\n    image: {{ .Values.image }}\n")
	g := &options.GlobalOptions{ProjectDir: t.TempDir(), ProjectName: "demo", TempDirName: "custom"}
	input := filepath.Join(g.ProjectDir, "image.txt")
	require.NoError(t, os.WriteFile(input, []byte("busybox"), 0600))
	install := newInstallOptions(g)
	addHelmFlags((&cobra.Command{}).Flags(), install.helm)
	install.Dir = chartDir
	install.values.FileValues = []string{"image=" + filepath.ToSlash(input)}
	local, err := resolveChart(t.Context(), g, install.ChartOptions, install.helm, nil, "", "")
	require.NoError(t, err)
	location, err := releaseChart(local, install)
	require.NoError(t, err)
	local.values, err = install.userValues(local.chartType, nil)
	require.NoError(t, err)
	project, err := prepareTeaChart(local, install)
	require.NoError(t, err)
	require.NoError(t, writeGenerated(g.GetTempDir(), &release.HistoryEntry{Files: project.files}))
	r := roundTripInstallRelease(t, install, location, local)
	assert.Equal(t, "teachart", r.Chart.DetectedType)
	require.NoError(t, os.Remove(input))
	opts := upgradeOptionsForTest(t, r)
	opts.GlobalOptions = g
	chart, err := resolveChart(t.Context(), g, opts.ChartOptions, opts.helm, nil, "", "")
	require.NoError(t, err)
	chart.values, err = opts.userValues(chart.chartType, r)
	require.NoError(t, err)
	keep := filepath.Join(g.GetTempDir(), "keep")
	require.NoError(t, os.WriteFile(keep, nil, 0600))
	project, err = prepareTeaChart(chart, opts)
	require.NoError(t, err)
	require.NoError(t, writeGenerated(g.GetTempDir(), &release.HistoryEntry{Files: project.files}))
	assert.FileExists(t, keep)
	assert.Equal(t, "demo", chart.metadata.Name)
	require.Len(t, project.composeFiles, 1)
	data, err := os.ReadFile(filepath.Join(g.GetTempDir(), project.composeFiles[0]))
	require.NoError(t, err)
	assert.Contains(t, string(data), "image: busybox")
}

func TestUninstallReleaseCleanup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		clean     bool
		services  []string
		remaining []string
	}{
		{"full", true, nil, nil},
		{"keep temp", false, nil, nil},
		{"partial", true, []string{"web"}, []string{"db"}},
		{"last named service", true, []string{"web"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "generated")
			require.NoError(t, release.Write(dir, &release.Release{Revision: 2}))
			entry := filepath.Join(release.HistoryPath(dir), "2.json")
			require.NoError(t, os.Mkdir(release.HistoryPath(dir), 0700))
			require.NoError(t, os.WriteFile(entry, []byte("{}"), 0600))
			require.NoError(t, cleanupUninstall(dir, tc.clean, tc.services, tc.remaining))
			if len(tc.services) > 0 {
				assert.FileExists(t, release.Path(dir))
				assert.FileExists(t, entry)
			} else if tc.clean {
				assert.NoDirExists(t, dir)
			} else {
				assert.DirExists(t, dir)
				assert.NoFileExists(t, release.Path(dir))
				assert.NoDirExists(t, release.HistoryPath(dir))
			}
		})
	}
}

func TestUpgradeReleaseHelp(t *testing.T) {
	out, err := executeRoot(t, "upgrade", "--help")
	require.NoError(t, err)
	for _, flag := range []string{"--dir", "--repo", "--chart-type"} {
		assert.NotContains(t, out, flag)
	}
	assert.Contains(t, out, "--reset-values")
	assert.Regexp(t, `--remove-orphans[^\n]*\(default true\)`, out)
	assert.Regexp(t, `--rollback-on-failure\S* [^\n]*--wait[^\n]*Data in volumes is not restored`, out)
	for _, command := range []string{"install", "rollback", "diff"} {
		out, err := executeRoot(t, command, "--help")
		require.NoError(t, err)
		assert.NotContains(t, out, "rollback-on-failure", command)
	}
}
