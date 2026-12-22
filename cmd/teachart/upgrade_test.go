// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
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
	_, err = prepareHelm(cmd, chart, opts, g.GetProjectOptions())
	if err != nil {
		return nil, nil, stderr.String(), err
	}
	location, err := releaseChart(chart, opts)
	require.NoError(t, err)
	location.Name, location.ChartVersion = chart.metadata.Name, chart.metadata.Version
	record := opts.newRelease(location, chart.values, previous, time.Now())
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
	assert.Equal(t, r.Helm, opts.newRelease(r.Chart, nil, r, now).Helm)

	opts = upgradeOptionsForTest(t, r, "--commit", "abc123", "--publish-all=false", "--strict=false", "--namespace=default", "--kube-version=", "--remove-orphans=false", "web", "web")
	assert.Equal(t, "abc123", opts.Commit)
	assert.Empty(t, opts.Version)
	assert.False(t, opts.removeOrphans)
	assert.Equal(t, []string{"web"}, opts.services)
	next := opts.newRelease(r.Chart, nil, r, now)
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

func TestUpgradeReleaseRejectsSourceChange(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("demo", 0700))
	for _, source := range []string{"git", "repo"} {
		t.Run(source, func(t *testing.T) {
			chart := release.Chart{Ref: "demo", Name: "demo", Source: source, ChartType: "auto"}
			if source == "repo" {
				chart.RepoURL = "https://example.org/charts"
			} else {
				chart.ResolvedCommit = "abcdef"
			}
			checkRejectedUpgrade(t, chart, "chart source changed: recorded "+source+", resolved local")
		})
	}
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
	require.NoError(t, release.Write(dir, opts.newRelease(location, nil, nil, time.Now())))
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
	previous := opts.newRelease(location, nil, nil, time.Now())
	previous.Revision = 7
	previous.Chart.Name, previous.Chart.ChartVersion = "helm-chart", "0.1.0"
	require.NoError(t, release.Write(dir, previous))
	stale := filepath.Join(dir, "stale")
	require.NoError(t, os.WriteFile(stale, nil, 0600))
	notes, err := prepareHelm(&cobra.Command{}, chart, opts, g.GetProjectOptions())
	require.NoError(t, err)
	assert.Contains(t, notes, "installed")
	assert.Equal(t, "helm-chart", chart.metadata.Name)
	assert.Equal(t, "0.1.0", chart.metadata.Version)
	assert.FileExists(t, stale, "containers may still use it until they are replaced")
	mounted, err := os.Open(filepath.Join(dir, "files"))
	require.NoError(t, err)
	defer func() { _ = mounted.Close() }()
	_, err = prepareHelm(&cobra.Command{}, chart, opts, g.GetProjectOptions())
	require.NoError(t, err)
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

type fakeCompose struct {
	up       func() error
	upErr    error
	services []string
	oneOff   []string
	listErr  error
}

func (f *fakeCompose) Up(context.Context, compose.UpOptions) error { return f.up() }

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
		change  func(*installOptions, *fakeCompose)
		err     error
		pruned  bool
		warning string
	}{
		"success":           {pruned: true},
		"up fails":          {change: func(_ *installOptions, c *fakeCompose) { c.upErr = upErr }, err: upErr},
		"service selection": {change: func(o *installOptions, _ *fakeCompose) { o.services = []string{"web"} }},
		"no recreate":       {change: func(o *installOptions, _ *fakeCompose) { o.noRecreate = true }},
		"no start":          {change: func(o *installOptions, _ *fakeCompose) { o.noStart = true }},
		"orphan":            {change: func(_ *installOptions, c *fakeCompose) { c.services = []string{"web", "removed"} }},
		"one-off":           {change: func(_ *installOptions, c *fakeCompose) { c.oneOff = []string{"web"} }},
		"prune fails": {change: func(_ *installOptions, c *fakeCompose) { c.listErr = errors.New("daemon is gone") },
			warning: "WARNING: stale files remain in"},
	} {
		t.Run(name, func(t *testing.T) {
			g := &options.GlobalOptions{ProjectDir: t.TempDir(), ProjectName: "demo", TempDirName: "generated"}
			files := filepath.Join(g.GetTempDir(), "files")
			client := &fakeCompose{services: []string{"web"}}
			linked := convert.SymlinksSupported(g.ProjectDir)
			ups := 0
			deploy := func(conf string, change func(*installOptions, *fakeCompose)) (string, error) {
				opts := newInstallOptions(g)
				opts.Dir = chartDir
				opts.values.Values = []string{"conf=" + conf}
				addHelmFlags((&cobra.Command{}).Flags(), opts.helm)
				chart, err := resolveChart(t.Context(), g, opts.ChartOptions, opts.helm, nil, "", "")
				require.NoError(t, err)
				chart.values, err = opts.userValues(chart.chartType, nil)
				require.NoError(t, err)
				location, err := releaseChart(chart, opts)
				require.NoError(t, err)
				location.Name, location.ChartVersion = "demo", "1.0.0"
				_, err = prepareHelm(&cobra.Command{}, chart, opts, g.GetProjectOptions())
				require.NoError(t, err)
				client.up = func() error {
					ups++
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
				if change != nil {
					change(opts, client)
				}
				cmd := &cobra.Command{}
				var stderr bytes.Buffer
				cmd.SetErr(&stderr)
				err = startRelease(t.Context(), cmd, client, opts, location, chart.values, nil)
				return stderr.String(), err
			}
			_, err := deploy("old", nil)
			require.NoError(t, err)
			before, err := os.ReadFile(release.Path(g.GetTempDir()))
			require.NoError(t, err)

			stderr, err := deploy("new", tc.change)
			assert.Equal(t, 2, ups)
			require.ErrorIs(t, err, tc.err)
			assert.Contains(t, stderr, tc.warning)
			assert.Equal(t, tc.warning == "", stderr == "")
			assert.FileExists(t, filepath.Join(files, "configmap-conf-new", "app.conf"))
			if tc.pruned {
				assert.NoDirExists(t, filepath.Join(files, "configmap-conf-old"))
			} else {
				assert.FileExists(t, filepath.Join(files, "configmap-conf-old", "app.conf"))
			}
			after, err := os.ReadFile(release.Path(g.GetTempDir()))
			require.NoError(t, err)
			assert.Equal(t, tc.err != nil, bytes.Equal(before, after), "the record describes the last successful release")

			if !tc.pruned {
				client.services, client.oneOff, client.listErr, client.upErr = []string{"web"}, nil, nil, nil
				_, err = deploy("new", nil)
				require.NoError(t, err)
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
	r := opts.newRelease(location, chart.values, nil, time.Now())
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
	_, err = prepareTeaChart(local, install, g.GetProjectOptions())
	require.NoError(t, err)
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
	project := g.GetProjectOptions()
	_, err = prepareTeaChart(chart, opts, project)
	require.NoError(t, err)
	assert.FileExists(t, keep)
	assert.Equal(t, "demo", chart.metadata.Name)
	require.Len(t, project.ConfigPaths, 1)
	data, err := os.ReadFile(project.ConfigPaths[0])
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
			require.NoError(t, cleanupUninstall(dir, tc.clean, tc.services, tc.remaining))
			if len(tc.services) > 0 {
				assert.FileExists(t, release.Path(dir))
			} else if tc.clean {
				assert.NoDirExists(t, dir)
			} else {
				assert.DirExists(t, dir)
				assert.NoFileExists(t, release.Path(dir))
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
}
