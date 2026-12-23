// Copyright © 2024 TeaChart Authors

package release

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReleaseRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".teachart")
	path := filepath.Join(dir, "teachart-release.json")
	require.Equal(t, path, Path(dir))
	r := &Release{
		SchemaVersion: SchemaVersion,
		Project:       "demo",
		Revision:      2,
		InstalledAt:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		Chart: Chart{
			Ref: "demo/chart", Dir: true, Source: "git", RepoURL: "https://example.org/charts",
			ChartType: "auto", DetectedType: "helm", Version: "latest", Commit: "abc",
			ResolvedCommit: "abcdef", Name: "chart", ChartVersion: "1.2.3", AppVersion: "nightly",
		},
		Helm:     Helm{Namespace: "demo", KubeVersion: "1.30", PublishAll: true, Strict: true},
		Services: []string{"web", "db"},
		Values:   map[string]interface{}{"web": map[string]interface{}{"port": int64(3001)}},
	}
	require.NoError(t, Write(dir, r))
	got, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, r, got)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"schemaVersion":1,"project":"demo","revision":2,
		"installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z",
		"chart":{"ref":"demo/chart","dir":true,"source":"git","repoURL":"https://example.org/charts",
			"chartType":"auto","detectedType":"helm","version":"latest","commit":"abc",
			"resolvedCommit":"abcdef","name":"chart","chartVersion":"1.2.3","appVersion":"nightly"},
		"helm":{"namespace":"demo","kubeVersion":"1.30","publishAll":true,"strict":true},
		"services":["web","db"],"values":{"web":{"port":3001}}
	}`, string(data))
}

func validRelease(revision int) *Release {
	now := time.Now().UTC()
	return &Release{
		Project: "demo", Revision: revision, InstalledAt: now, UpdatedAt: now,
		Chart: Chart{Ref: "demo", Source: "git", ResolvedCommit: "abcdef", Name: "demo", ChartVersion: "1.0.0", ChartType: "auto", DetectedType: "teachart"},
	}
}

func TestReleaseHelmMetadata(t *testing.T) {
	dir := t.TempDir()
	r := validRelease(1)
	r.Chart.DetectedType = "helm"
	r.Services = []string{"db-0-init-prepare", "api"}
	zero := 0
	r.ServiceIdentities = map[string]ServiceIdentity{
		"db-0-init-prepare": {Workload: "team/StatefulSet/db", Container: "prepare", Init: true, Ordinal: &zero},
		"api":               {Workload: "team/Deployment/api", Container: "server"},
	}
	r.VolumeOwners = map[string]string{"data": "team/StatefulSet/db/0/data"}
	r.SubPathVolumes = map[string][]string{"data": {"a/b", "pg"}}
	r.Helm = Helm{Ingress: true, IngressHTTPPort: 8080, IngressHTTPSPort: 8443}
	require.NoError(t, Write(dir, r))
	got, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, 1, got.SchemaVersion)
	require.Equal(t, r.Helm, got.Helm)
	require.Equal(t, r.ServiceIdentities, got.ServiceIdentities)
	require.Equal(t, r.VolumeOwners, got.VolumeOwners)
	require.Equal(t, r.SubPathVolumes, got.SubPathVolumes)
}

func TestReleaseNumberRoundTrip(t *testing.T) {
	dir := t.TempDir()
	r := validRelease(1)
	r.Values = map[string]any{
		"port":  int64(3001),
		"ratio": 1.5,
		"items": []any{
			map[string]any{"id": int64(9007199254740993), "port": float64(3001)},
			int64(-7), "123", true, nil, 1e20, 1e-9,
		},
	}
	require.NoError(t, Write(dir, r))
	got, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, r.Values, got.Values)
}

func TestReadOptionalValues(t *testing.T) {
	dir := t.TempDir()
	for _, suffix := range []string{"", `,"values":null`} {
		data := `{"schemaVersion":1,"project":"demo","revision":1,
			"installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z",
			"chart":{"ref":"demo","source":"git","resolvedCommit":"abcdef","name":"demo","chartVersion":"1.0.0",
			"chartType":"helm","detectedType":"helm"}` + suffix + `}`
		require.NoError(t, os.WriteFile(Path(dir), []byte(data), 0600))
		r, err := Read(dir)
		require.NoError(t, err)
		require.Nil(t, r.Values)
		require.Nil(t, r.ServiceIdentities)
		require.Nil(t, r.VolumeOwners)
		require.Nil(t, r.SubPathVolumes)
	}
}

func TestHostlessRepoURLRoundTrip(t *testing.T) {
	dir := t.TempDir()
	r := validRelease(1)
	r.Chart.Source = "repo"
	r.Chart.ResolvedCommit = ""
	r.Chart.RepoURL = "file:///charts"
	require.NoError(t, Write(dir, r))
	got, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, r.Chart, got.Chart)
}

func TestReadInvalidRepoURL(t *testing.T) {
	for _, tc := range []struct{ name, field string }{
		{"missing", ""},
		{"empty", `,"repoURL":""`},
		{"missing scheme", `,"repoURL":"//example.org/charts"`},
		{"missing HTTP host", `,"repoURL":"http:///charts"`},
		{"missing HTTPS host", `,"repoURL":"https:///charts"`},
		{"port only", `,"repoURL":"https://:443/charts"`},
		{"invalid escape", `,"repoURL":"https://example.org/%zz?access_token=sample-token"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			data := []byte(`{"schemaVersion":1,"project":"demo","revision":1,
				"installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z",
				"chart":{"ref":"demo","source":"repo","name":"demo","chartVersion":"1.0.0",
				"chartType":"auto","detectedType":"helm"` + tc.field + `}}`)
			require.NoError(t, os.WriteFile(Path(dir), data, 0600))
			_, err := Read(dir)
			require.ErrorContains(t, err, Path(dir))
			require.ErrorContains(t, err, "chart.repoURL")
			require.NotContains(t, err.Error(), "sample-token")
			after, err := os.ReadFile(Path(dir))
			require.NoError(t, err)
			require.Equal(t, data, after)
		})
	}
}

func TestReadIncompleteRelease(t *testing.T) {
	for _, tc := range []struct {
		field string
		edit  func(*Release)
	}{
		{"project", func(r *Release) { r.Project = "" }},
		{"revision", func(r *Release) { r.Revision = 0 }},
		{"installedAt", func(r *Release) { r.InstalledAt = time.Time{} }},
		{"updatedAt", func(r *Release) { r.UpdatedAt = time.Time{} }},
		{"chart.ref", func(r *Release) { r.Chart.Ref = "" }},
		{"chart.ref", func(r *Release) { r.Chart.Source = "local" }},
		{"chart.resolvedCommit", func(r *Release) { r.Chart.ResolvedCommit = "" }},
		{"chart.source", func(r *Release) { r.Chart.Source = "unknown" }},
		{"chart.name", func(r *Release) { r.Chart.Name = "" }},
		{"chart.chartVersion", func(r *Release) { r.Chart.ChartVersion = " " }},
		{"chart.chartType", func(r *Release) { r.Chart.ChartType = "" }},
		{"chart.chartType", func(r *Release) { r.Chart.ChartType = "invalid" }},
		{"chart.detectedType", func(r *Release) { r.Chart.DetectedType = "auto" }},
		{"chart.detectedType", func(r *Release) { r.Chart.DetectedType = "" }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			dir := t.TempDir()
			r := validRelease(1)
			tc.edit(r)
			require.NoError(t, Write(dir, r))
			_, err := Read(dir)
			require.ErrorContains(t, err, Path(dir))
			require.ErrorContains(t, err, tc.field)
		})
	}
}

func TestWritePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix permission bits")
	}
	dir := t.TempDir()
	for i := range 2 {
		if i == 1 {
			require.NoError(t, os.Chmod(Path(dir), 0644))
		}
		require.NoError(t, Write(dir, &Release{}))
		info, err := os.Stat(Path(dir))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}
}

func TestFailedWritePreservesRelease(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Write(dir, validRelease(1)))
	require.Error(t, Write(dir, &Release{Values: map[string]interface{}{"bad": make(chan int)}}))
	r, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, 1, r.Revision)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestRemoveAndReadMissing(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Write(dir, &Release{}))
	require.NoError(t, WriteHistory(dir, historyEntry(1, OperationInstall, StatusDeployed)))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), nil, 0600))
	require.NoError(t, Remove(dir))
	require.NoError(t, Remove(dir))
	require.NoDirExists(t, HistoryPath(dir))
	require.FileExists(t, filepath.Join(dir, "compose.yaml"))
	_, err := Read(dir)
	require.ErrorIs(t, err, ErrNotFound)
	require.EqualError(t, err, "no teachart release found in "+dir)
}

func TestReadInvalidRelease(t *testing.T) {
	dir := t.TempDir()
	for _, content := range []string{
		`{bad`, `{"schemaVersion":2}`, `{"schemaVersion":1}`,
		`{"schemaVersion":1,"project":"demo","revision":1,"chart":{"ref":"demo","source":"git","name":"demo"}}`,
		`{"schemaVersion":1,"project":"demo","revision":1,"chart":{"ref":"demo","name":"demo","source":"git"}} {}`,
	} {
		require.NoError(t, os.WriteFile(Path(dir), []byte(content), 0600))
		_, err := Read(dir)
		require.ErrorContains(t, err, Path(dir))
		data, err := os.ReadFile(Path(dir))
		require.NoError(t, err)
		require.Equal(t, content, string(data))
	}
}

func TestCleanDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".teachart")
	require.NoError(t, CleanDir(dir))
	require.NoError(t, Write(dir, validRelease(3)))
	require.NoError(t, WriteHistory(dir, historyEntry(3, OperationInstall, StatusDeployed)))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "nested"), 0700))
	for _, parent := range []string{dir, filepath.Join(dir, "nested")} {
		require.NoError(t, os.WriteFile(filepath.Join(parent, "compose.yaml"), nil, 0600))
	}
	require.NoError(t, CleanDir(dir))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, HistoryDirName, entries[0].Name())
	require.Equal(t, FileName, entries[1].Name())
	_, err = ReadHistory(dir, 3)
	require.NoError(t, err)
	r, err := Read(dir)
	require.NoError(t, err)
	require.Equal(t, 3, r.Revision)
}

func TestMergeValues(t *testing.T) {
	type values = map[string]interface{}
	base := values{
		"web": values{"ports": values{"http": 80, "https": 443}},
		"db":  true, "cache": values{"enabled": true}, "hosts": []interface{}{"old"},
	}
	override := values{
		"web": values{"ports": values{"http": 3001}},
		"db":  values{"enabled": false}, "cache": false, "hosts": []interface{}{values{"name": "new"}},
	}
	merged := MergeValues(base, override)
	require.Equal(t, values{
		"web": values{"ports": values{"http": 3001, "https": 443}},
		"db":  values{"enabled": false}, "cache": false, "hosts": []interface{}{values{"name": "new"}},
	}, merged)
	merged["web"].(values)["ports"].(values)["http"] = 8080
	merged["hosts"].([]interface{})[0].(values)["name"] = "changed"
	require.Equal(t, values{"http": 80, "https": 443}, base["web"].(values)["ports"])
	require.Equal(t, values{"http": 3001}, override["web"].(values)["ports"])
	require.Equal(t, []interface{}{values{"name": "new"}}, override["hosts"])
}
