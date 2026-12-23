// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli/values"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func newChartDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	writeFiles(t, dir, files)
	return dir
}

const demoChartYAML = "apiVersion: v2\nname: demo\nversion: 0.1.0\n"

const demoConfigMap = `apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .Release.Name }}
  namespace: {{ .Release.Namespace }}
data:
  chart: {{ .Chart.Name }}
  kube: {{ .Capabilities.KubeVersion.Version }}
`

func TestParseChartType(t *testing.T) {
	for _, valid := range []string{"auto", "helm", "teachart"} {
		got, err := ParseChartType(valid)
		if err != nil || string(got) != valid {
			t.Errorf("ParseChartType(%q) = %q, %v", valid, got, err)
		}
	}
	_, err := ParseChartType("docker")
	if err == nil || !strings.Contains(err.Error(), "auto") || !strings.Contains(err.Error(), "teachart") {
		t.Errorf("expected an error listing valid values, got %v", err)
	}
}

func TestDetectType(t *testing.T) {
	helmDir := newChartDir(t, map[string]string{"Chart.yaml": demoChartYAML})
	teaDir := newChartDir(t, map[string]string{"Chart.yaml": "name: demo\nversion: 0.1.0\n"})

	if got, err := DetectType(helmDir); err != nil || got != TypeHelm {
		t.Errorf("helm dir: got %q, %v", got, err)
	}
	if got, err := DetectType(teaDir); err != nil || got != TypeTeaChart {
		t.Errorf("teachart dir: got %q, %v", got, err)
	}

	archive := filepath.Join(t.TempDir(), "demo-0.1.0.tgz")
	writeArchive(t, archive, map[string]string{
		"demo/templates/Chart.yaml": "ignored: true\n",
		"demo/Chart.yaml":           demoChartYAML,
	})
	if got, err := DetectType(archive); err != nil || got != TypeHelm {
		t.Errorf("helm archive: got %q, %v", got, err)
	}

	if _, err := DetectType(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("expected an error for a missing path")
	}
}

func writeArchive(t *testing.T, path string, groups ...map[string]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	for _, files := range groups {
		for name, content := range files {
			header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}
			if err := tw.WriteHeader(header); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSourceKind(t *testing.T) {
	existing := t.TempDir()
	tests := []struct {
		name   string
		source Source
		want   SourceKind
	}{
		{"existing path", Source{Ref: existing}, SourceLocal},
		{"existing path beats repo", Source{Ref: existing, RepoURL: "https://example.com"}, SourceLocal},
		{"oci", Source{Ref: "oci://ghcr.io/org/chart"}, SourceOCI},
		{"repo", Source{Ref: "podinfo", RepoURL: "https://example.com"}, SourceRepo},
		{"git repo name", Source{Ref: "gitea"}, SourceGit},
	}
	for _, tt := range tests {
		if got := tt.source.Kind(); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestSourceValidate(t *testing.T) {
	err := Source{Ref: "oci://ghcr.io/org/chart", RepoURL: "https://example.com"}.Validate()
	if err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Errorf("expected a conflict error, got %v", err)
	}
	if err := (Source{Ref: "oci://ghcr.io/org/chart"}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (Source{Ref: "podinfo", RepoURL: "https://example.com"}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestLocateRejectsGitSource(t *testing.T) {
	if _, err := Locate(context.Background(), Source{Ref: "no-such-git-repo-name"}, SourceGit); err == nil {
		t.Error("expected an error for a git source")
	}
}

func TestLocateLocalPathIsAbsolute(t *testing.T) {
	dir := newChartDir(t, map[string]string{"Chart.yaml": demoChartYAML})
	got, err := Locate(context.Background(), Source{Ref: dir}, SourceLocal)
	if err != nil || got != dir {
		t.Errorf("got %q, %v, want %q", got, err, dir)
	}
}

func TestLocateFromRepo(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "demo-0.1.0.tgz")
	writeArchive(t, archive, map[string]string{
		"demo/Chart.yaml":               demoChartYAML,
		"demo/templates/configmap.yaml": demoConfigMap,
	})
	archiveBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = fmt.Fprintf(w, "apiVersion: v1\nentries:\n  demo:\n    - name: demo\n      version: 0.1.0\n      apiVersion: v2\n      urls:\n        - %s/demo-0.1.0.tgz\n", serverURL)
		case "/demo-0.1.0.tgz":
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	serverURL = server.URL

	cache := t.TempDir()
	t.Setenv("HELM_REPOSITORY_CACHE", cache)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(t.TempDir(), "repositories.yaml"))

	located, err := Locate(context.Background(), Source{Ref: "demo", RepoURL: server.URL, Version: "latest"}, SourceRepo)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(located) != cache {
		t.Errorf("chart %s was not placed in the Helm cache %s", located, cache)
	}
	ch, err := loader.Load(located)
	if err != nil || ch.Name() != "demo" {
		t.Fatalf("loaded chart: %v, %v", ch, err)
	}

	_, err = Locate(context.Background(), Source{Ref: "demo", RepoURL: server.URL, Version: ">=9.0.0"}, SourceRepo)
	if err == nil || !strings.Contains(err.Error(), "demo") || !strings.Contains(err.Error(), ">=9.0.0") {
		t.Errorf("expected an error naming chart and version, got %v", err)
	}

	_, err = Locate(context.Background(), Source{Ref: "demo", RepoURL: "http://127.0.0.1:1"}, SourceRepo)
	if err == nil || !strings.Contains(err.Error(), "demo") {
		t.Errorf("expected an error naming the chart, got %v", err)
	}
}

func TestLoadAttachesFileDependencyWithoutWriting(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	writeFiles(t, root, map[string]string{
		"parent/Chart.yaml":              "apiVersion: v2\nname: parent\nversion: 0.1.0\ndependencies:\n  - name: child\n    version: 0.2.0\n    repository: file://../child\n",
		"child/Chart.yaml":               "apiVersion: v2\nname: child\nversion: 0.2.0\n",
		"child/templates/configmap.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: from-child\n",
	})

	ch, err := Load(parent, Source{Ref: parent})
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Dependencies()) != 1 || ch.Dependencies()[0].Name() != "child" {
		t.Fatalf("dependency not attached: %v", ch.Dependencies())
	}

	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "Chart.yaml" {
			t.Errorf("unexpected file written to the chart directory: %s", entry.Name())
		}
	}

	rendered, err := Render(ch, RenderOptions{ReleaseName: "rel"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rendered.Manifests) != 1 || rendered.Manifests[0].Name != "parent/charts/child/templates/configmap.yaml" {
		t.Errorf("unexpected manifests: %+v", rendered.Manifests)
	}
}

func TestTeaChartVendoredDependencies(t *testing.T) {
	const sub = "name: sub\nversion: 1.0.0\ndependencies:\n  - name: leaf\n    repository: file://leaf\n"
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":                      "name: parent\nversion: 1.0.0\ndependencies:\n  - name: sub\n    version: 9.0.0\n    repository: file://missing\n  - name: packed\n",
		"charts/sub-v1/Chart.yaml":        sub,
		"charts/sub-v1/leaf/Chart.yaml":   "name: leaf\nversion: 1.0.0\n",
		"charts/sub-copy/Chart.yaml":      sub,
		"charts/sub-copy/leaf/Chart.yaml": "name: leaf\nversion: 2.0.0\n",
	})
	writeArchive(t, filepath.Join(dir, "charts/packed.tgz"), map[string]string{
		"packed/Chart.yaml": "name: packed\nversion: 1.0.0\n",
	})
	ch, err := (Dependencies{}).LoadTeaChart(dir)
	require.NoError(t, err)
	require.Len(t, ch.Dependencies(), 3)
	var versions []string
	for _, sub := range ch.Dependencies() {
		if sub.Name() == "sub" {
			require.Len(t, sub.Dependencies(), 1)
			require.Equal(t, "leaf", sub.Dependencies()[0].Name())
			versions = append(versions, sub.Dependencies()[0].Metadata.Version)
		}
	}
	require.ElementsMatch(t, []string{"1.0.0", "2.0.0"}, versions)
}

func TestTeaChartRejectsVendoredHelmCharts(t *testing.T) {
	const parent = "name: parent\nversion: 1.0.0\n"
	const child = "apiVersion: v1\nname: cache\nversion: 1.0.0\n"
	for _, tc := range []struct {
		name    string
		nested  bool
		archive bool
	}{
		{"directory", false, false},
		{"archive", false, true},
		{"nested directory", true, false},
		{"nested archive", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newChartDir(t, map[string]string{"Chart.yaml": parent})
			vendor := filepath.Join(dir, "charts")
			owner := "parent"
			if tc.nested {
				owner = "middle"
				writeFiles(t, vendor, map[string]string{"middle/Chart.yaml": "name: middle\nversion: 1.0.0\n"})
				vendor = filepath.Join(vendor, "middle", "charts")
			}
			files := map[string]string{"cache/Chart.yaml": child}
			if tc.archive {
				require.NoError(t, os.MkdirAll(vendor, 0755))
				writeArchive(t, filepath.Join(vendor, "cache.tgz"), files)
			} else {
				writeFiles(t, vendor, files)
			}
			_, err := (Dependencies{}).LoadTeaChart(dir)
			require.ErrorContains(t, err, fmt.Sprintf(`cannot resolve dependency "cache" of chart %q`, owner))
			require.ErrorContains(t, err, "teachart charts can only depend on teachart charts")
		})
	}
}

func TestTeaChartRejectsDuplicateDependencyMetadata(t *testing.T) {
	dir := newChartDir(t, map[string]string{"Chart.yaml": "name: parent\nversion: 1.0.0\n"})
	require.NoError(t, os.Mkdir(filepath.Join(dir, "charts"), 0755))
	const child = "name: cache\nversion: 1.0.0\n"
	writeArchive(t, filepath.Join(dir, "charts/cache.tgz"),
		map[string]string{"cache/Chart.yaml": child},
		map[string]string{"cache/Chart.yaml": "apiVersion: v2\n" + child},
	)
	_, err := (Dependencies{}).LoadTeaChart(dir)
	require.ErrorContains(t, err, `cannot resolve dependency "cache" of chart "parent"`)
	require.ErrorContains(t, err, "duplicate Chart.yaml")
}

func TestTeaChartRejectsMismatchedDependencyName(t *testing.T) {
	for _, alias := range []string{"", "replica"} {
		dir := newChartDir(t, map[string]string{
			"Chart.yaml":       "name: parent\nversion: 1.0.0\ndependencies:\n  - name: cache\n    repository: file://child\n    condition: cache.enabled\n    alias: " + alias + "\n",
			"values.yaml":      "cache:\n  enabled: false\n",
			"child/Chart.yaml": "name: unexpected\nversion: 1.0.0\n",
		})
		_, err := (Dependencies{}).LoadTeaChart(dir)
		require.ErrorContains(t, err, `cannot resolve dependency "cache" of chart "parent"`)
		require.ErrorContains(t, err, `fetched chart name "unexpected"`)
	}
}

func TestTeaChartDependencyCycle(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		"Chart.yaml": "name: loop\nversion: 1.0.0\ndependencies:\n  - name: loop\n    repository: file://.\n",
	})
	_, err := (Dependencies{}).LoadTeaChart(dir)
	require.ErrorContains(t, err, "nested deeper than 10 levels")
}

func TestGitDependencyIgnoresLock(t *testing.T) {
	const dependency = "dependencies:\n  - name: child\n    repository: git+ssh://git@example.org/child\n"
	const parent = "name: parent\nversion: 1.0.0\n"
	dir := newChartDir(t, map[string]string{
		"Chart.yaml": parent + dependency,
		"Chart.lock": dependency + "    version: 1.0.0\n",
	})
	cleanups := 0
	deps := Dependencies{FetchGit: func(remote, version string) (string, func(), error) {
		require.Equal(t, "ssh://git@example.org/child", remote)
		require.Empty(t, version)
		return newChartDir(t, map[string]string{"Chart.yaml": "name: child\nversion: 2.0.0\n"}), func() { cleanups++ }, nil
	}}
	ch, err := deps.LoadTeaChart(dir)
	require.NoError(t, err)
	require.Len(t, ch.Dependencies(), 1)
	require.Equal(t, 1, cleanups)
	writeFiles(t, dir, map[string]string{"Chart.yaml": "apiVersion: v2\n" + parent + dependency})
	_, err = Load(dir, Source{})
	require.ErrorContains(t, err, "is not supported")
}

func TestGitDependencyFetchCleanup(t *testing.T) {
	const child = "name: child\nversion: 1.0.0\n"
	const nested = child + "dependencies:\n  - name: leaf\n    repository: file://leaf\n"
	for _, tc := range []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{"resolved", map[string]string{"Chart.yaml": nested, "leaf/Chart.yaml": "name: leaf\nversion: 1.0.0\n"}, ""},
		{"invalid chart", map[string]string{"Chart.yaml": "name: ["}, `cannot resolve dependency "child" of chart "parent"`},
		{"name mismatch", map[string]string{"Chart.yaml": "name: other\nversion: 1.0.0\n"}, `fetched chart name "other"`},
		{"nested failure", map[string]string{"Chart.yaml": nested}, `cannot resolve dependency "leaf" of chart "child"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := newChartDir(t, map[string]string{
				"Chart.yaml": "name: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    repository: git+https://example.org/child\n",
			})
			checkout := newChartDir(t, tc.files)
			cleanups := 0
			deps := Dependencies{FetchGit: func(string, string) (string, func(), error) {
				return checkout, func() {
					cleanups++
					require.NoError(t, os.RemoveAll(checkout))
				}, nil
			}}
			_, err := deps.LoadTeaChart(parent)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			require.Equal(t, 1, cleanups)
		})
	}
}

func TestTeaChartRepositoryDependency(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("HELM_REPOSITORY_CACHE", cache)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(cache, "repositories.yaml"))
	archive := filepath.Join(t.TempDir(), "child.tgz")
	writeArchive(t, archive, map[string]string{"child/Chart.yaml": "name: child\nversion: 1.0.0\n"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/index.yaml" {
			_, _ = fmt.Fprint(w, "apiVersion: v1\nentries:\n  child:\n    - {name: child, version: 1.0.0, apiVersion: v1, urls: [child.tgz]}\n")
			return
		}
		http.ServeFile(w, r, archive)
	}))
	defer server.Close()
	dir := newChartDir(t, map[string]string{
		"Chart.yaml": "name: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: '>=0.1.0'\n    repository: " + server.URL + "\n",
	})
	deps := Dependencies{Source: Source{RepoURL: server.URL, Username: "test", Password: "dummy"}}
	ch, err := deps.LoadTeaChart(dir)
	require.NoError(t, err)
	require.Len(t, ch.Dependencies(), 1)
	deps.Source.RepoURL = "https://example.org"
	_, err = deps.LoadTeaChart(dir)
	require.ErrorContains(t, err, "401")
}

func TestLoadReportsMissingDependency(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 0.1.0\ndependencies:\n  - name: child\n    version: 0.2.0\n    repository: file://../nowhere\n",
	})
	if _, err := Load(dir, Source{Ref: dir}); err == nil || !strings.Contains(err.Error(), "child") {
		t.Errorf("expected an error naming the dependency, got %v", err)
	}
}

func TestRender(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":               demoChartYAML,
		"templates/configmap.yaml": demoConfigMap,
		"templates/NOTES.txt":      "notes for {{ .Release.Name }}\n",
		"templates/hook.yaml":      "apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: hook\n  annotations:\n    helm.sh/hook: pre-install\n",
		"templates/lookup.yaml":    "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: lookup\ndata:\n  found: {{ (lookup \"v1\" \"Pod\" \"default\" \"x\") | empty | quote }}\n",
	})
	ch, err := Load(dir, Source{Ref: dir})
	if err != nil {
		t.Fatal(err)
	}

	rendered, err := Render(ch, RenderOptions{ReleaseName: "rel", Namespace: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	out := rendered.ManifestsYAML()
	for _, want := range []string{
		"# Source: demo/templates/configmap.yaml",
		"name: rel",
		"namespace: prod",
		"chart: demo",
		"kube: " + defaultKubeVersion().Version,
		"found: \"true\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if rendered.Notes != "notes for rel\n" {
		t.Errorf("notes: %q", rendered.Notes)
	}
	last := rendered.Manifests[len(rendered.Manifests)-1]
	if last.Name != "demo/templates/hook.yaml" {
		t.Errorf("hooks must come last, got %s", last.Name)
	}
	if strings.Contains(out, "NOTES") {
		t.Errorf("NOTES.txt leaked into the manifests:\n%s", out)
	}

	defaults, err := Render(ch, RenderOptions{ReleaseName: "rel"})
	if err != nil || !strings.Contains(defaults.ManifestsYAML(), "namespace: default") {
		t.Errorf("default namespace missing: %v", err)
	}

	overridden, err := Render(ch, RenderOptions{ReleaseName: "rel", KubeVersion: "v1.20.3"})
	if err != nil || !strings.Contains(overridden.ManifestsYAML(), "kube: v1.20.3") {
		t.Errorf("kube version override missing: %v", err)
	}

	if _, err := Render(ch, RenderOptions{ReleaseName: "rel", KubeVersion: "not-a-version"}); err == nil {
		t.Error("expected an error for an invalid kube version")
	}
}

func TestKubeVersionFromBuildInfo(t *testing.T) {
	clientGo := func(version string, replace *debug.Module) *debug.BuildInfo {
		return &debug.BuildInfo{Deps: []*debug.Module{
			{Path: "k8s.io/client-go", Version: version, Replace: replace},
		}}
	}
	v137 := chartutil.KubeVersion{Version: "v1.37.0", Major: "1", Minor: "37"}
	fallback := chartutil.DefaultCapabilities.KubeVersion
	for _, tc := range []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want chartutil.KubeVersion
	}{
		{"plain", clientGo("v0.37.2", nil), true, v137},
		{"unbased pseudo-version", clientGo("v0.0.0-20240101120000-abcdef123456", nil), true,
			chartutil.KubeVersion{Version: "v1.0.0", Major: "1", Minor: "0"}},
		{"pseudo-version after tag", clientGo("v0.37.1-0.20240101120000-abcdef123456", nil), true, v137},
		{"client-go second", &debug.BuildInfo{Deps: []*debug.Module{
			{Path: "k8s.io/api", Version: "v0.31.1"},
			{Path: "k8s.io/client-go", Version: "v0.37.2"},
		}}, true, v137},
		{"client-go among unrelated dependencies", &debug.BuildInfo{Deps: []*debug.Module{
			{Path: "example.com/a", Version: "v0.30.1"},
			{Path: "k8s.io/api", Version: "v0.31.1"},
			{Path: "k8s.io/client-go", Version: "v0.37.2"},
			{Path: "k8s.io/utils", Version: "v0.32.1"},
			{Path: "example.com/b", Version: "v0.33.1"},
		}}, true, v137},
		{"local replacement", clientGo("v0.37.2", &debug.Module{Path: "../client-go"}), true, v137},
		{"versioned replacement", clientGo("v0.37.2", &debug.Module{Path: "k8s.io/client-go", Version: "v0.30.1"}), true, v137},
		{"missing client-go", &debug.BuildInfo{Deps: []*debug.Module{{Path: "k8s.io/api", Version: "v0.37.2"}}}, true, fallback},
		{"invalid version", clientGo("invalid", nil), true, fallback},
		{"unsupported major", clientGo("v1.37.2", nil), true, fallback},
		{"nil info", nil, true, fallback},
		{"unavailable info", clientGo("v0.37.2", nil), false, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := kubeVersionFromBuildInfo(tc.info, tc.ok); got != tc.want {
				t.Fatalf("Kubernetes version = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRenderDefaultKubeVersion(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Skip("build info unavailable")
	}
	var want string
	for _, dep := range info.Deps {
		if dep.Path != "k8s.io/client-go" {
			continue
		}
		parts := strings.SplitN(dep.Version, ".", 3)
		if len(parts) != 3 || parts[0] != "v0" || parts[1] == "" {
			t.Fatalf("unexpected client-go version %q", dep.Version)
		}
		want = "v1." + parts[1] + ".0"
		break
	}
	if want == "" {
		t.Skip("client-go missing from build info")
	}
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":               demoChartYAML + fmt.Sprintf("kubeVersion: '=%s'\n", want),
		"templates/configmap.yaml": demoConfigMap,
	})
	ch, err := Load(dir, Source{Ref: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(ch, RenderOptions{ReleaseName: "rel"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Render(ch, RenderOptions{ReleaseName: "rel", KubeVersion: "1.22.1"}); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Errorf("expected incompatible version, got %v", err)
	}
}

func TestRenderValuesAndSchema(t *testing.T) {
	dir := newChartDir(t, map[string]string{
		"Chart.yaml":               demoChartYAML,
		"values.yaml":              "replicas: 1\n",
		"values.schema.json":       `{"type":"object","properties":{"replicas":{"type":"integer"}}}`,
		"templates/configmap.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  replicas: {{ .Values.replicas | quote }}\n",
	})
	ch, err := Load(dir, Source{Ref: dir})
	if err != nil {
		t.Fatal(err)
	}

	rendered, err := Render(ch, RenderOptions{ReleaseName: "rel", Values: values.Options{Values: []string{"replicas=3"}}})
	if err != nil || !strings.Contains(rendered.ManifestsYAML(), `replicas: "3"`) {
		t.Fatalf("--set not applied: %v", err)
	}

	rendered, err = Render(ch, RenderOptions{ReleaseName: "rel", Values: values.Options{StringValues: []string{"replicas=many"}}})
	if err == nil || rendered != nil {
		t.Errorf("expected a schema error and no output, got %v, %v", rendered, err)
	}
}

func TestLoadFetchesDependencyAtLockedVersion(t *testing.T) {
	archives := map[string][]byte{}
	for _, version := range []string{"1.0.0", "2.0.0"} {
		archive := filepath.Join(t.TempDir(), "child.tgz")
		writeArchive(t, archive, map[string]string{
			"child/Chart.yaml": "apiVersion: v2\nname: child\nversion: " + version + "\n",
		})
		content, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		archives["/child-"+version+".tgz"] = content
	}

	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = fmt.Fprintf(w, "apiVersion: v1\nentries:\n  child:\n    - {name: child, version: 2.0.0, apiVersion: v2, urls: [%s/child-2.0.0.tgz]}\n    - {name: child, version: 1.0.0, apiVersion: v2, urls: [%s/child-1.0.0.tgz]}\n", serverURL, serverURL)
			return
		}
		if content, ok := archives[r.URL.Path]; ok {
			_, _ = w.Write(content)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	serverURL = server.URL

	t.Setenv("HELM_REPOSITORY_CACHE", t.TempDir())
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(t.TempDir(), "repositories.yaml"))

	chartYAML := "apiVersion: v2\nname: parent\nversion: 0.1.0\ndependencies:\n  - name: child\n    version: \">=1.0.0\"\n    repository: " + server.URL + "\n"
	lock := "dependencies:\n- name: child\n  repository: " + server.URL + "\n  version: 1.0.0\ndigest: sha256:0\ngenerated: \"2024-01-01T00:00:00Z\"\n"

	versionOf := func(files map[string]string) string {
		dir := newChartDir(t, files)
		ch, err := Load(dir, Source{Ref: dir})
		if err != nil {
			t.Fatal(err)
		}
		if len(ch.Dependencies()) != 1 {
			t.Fatalf("dependency not attached: %v", ch.Dependencies())
		}
		return ch.Dependencies()[0].Metadata.Version
	}

	if got := versionOf(map[string]string{"Chart.yaml": chartYAML, "Chart.lock": lock}); got != "1.0.0" {
		t.Errorf("locked chart resolved version %s, want 1.0.0", got)
	}
	if got := versionOf(map[string]string{"Chart.yaml": chartYAML}); got != "2.0.0" {
		t.Errorf("unlocked chart resolved version %s, want 2.0.0", got)
	}

	lockFor := func(repository, version string) string {
		return "dependencies:\n- name: child\n  repository: " + repository + "\n  version: " + version + "\ndigest: sha256:0\ngenerated: \"2024-01-01T00:00:00Z\"\n"
	}
	staleLocks := map[string]string{
		"lock for another repository":    lockFor("https://other.example.com/charts", "1.0.0"),
		"lock version outside the range": lockFor(server.URL, "0.5.0"),
	}
	for name, staleLock := range staleLocks {
		if got := versionOf(map[string]string{"Chart.yaml": chartYAML, "Chart.lock": staleLock}); got != "2.0.0" {
			t.Errorf("%s: resolved version %s, want 2.0.0 from Chart.yaml", name, got)
		}
	}
}
