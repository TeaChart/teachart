// Copyright © 2024 TeaChart Authors

package release

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var historyStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func historyEntry(revision int, operation Operation, status Status) *HistoryEntry {
	r := validRelease(revision)
	r.SchemaVersion = SchemaVersion
	r.InstalledAt = historyStart
	r.UpdatedAt = historyStart.Add(time.Duration(revision) * time.Hour)
	return &HistoryEntry{
		SchemaVersion: HistorySchemaVersion,
		Operation:     operation,
		Status:        status,
		TempDir:       "/project/.teachart",
		Release:       *r,
		ComposeFiles:  []string{"compose.yaml"},
		Files:         []File{{Path: "compose.yaml", Content: []byte("services: {}\n"), Mode: 0644}},
	}
}

func rollbackEntry(revision, target int, status Status) *HistoryEntry {
	e := historyEntry(revision, OperationRollback, status)
	e.Target = target
	return e
}

func loadHistory(t *testing.T, dir string, entries ...*HistoryEntry) *History {
	t.Helper()
	for _, e := range entries {
		require.NoError(t, WriteHistory(dir, e))
	}
	h, err := LoadHistory(dir)
	require.NoError(t, err)
	return h
}

func corruptHistory(t *testing.T, dir string, revision int) {
	t.Helper()
	require.NoError(t, os.MkdirAll(HistoryPath(dir), 0700))
	require.NoError(t, os.WriteFile(revisionPath(dir, revision), []byte("{bad"), 0600))
}

func historyRevisions(t *testing.T, dir string) []int {
	t.Helper()
	h, err := LoadHistory(dir)
	require.NoError(t, err)
	revisions := []int{}
	for revision := h.highest(); revision > 0; revision-- {
		if _, err := os.Stat(revisionPath(dir, revision)); err == nil {
			revisions = append(revisions, revision)
		}
	}
	return revisions
}

func TestHistoryRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".teachart")
	zero := 0
	e := rollbackEntry(12, 3, StatusPending)
	e.Release.Values = map[string]any{
		"port": int64(9007199254740993), "ratio": float64(2), "items": []any{int64(1), 1.5, nil},
	}
	e.ComposeFiles = []string{"z.yaml", "charts/db/a.yaml", "compose.yaml"}
	e.Files = []File{
		{Path: "charts/db/a.yaml", Content: []byte("a"), Mode: 0644},
		{Path: "compose.yaml", Content: []byte{0, 0xff, '\n'}, Mode: 0600},
		{Path: "files/config", Mode: os.ModeDir | 0755},
		{Path: "files/config/current", Content: []byte("../data"), Mode: os.ModeSymlink | 0777},
		{Path: "start.sh", Content: []byte("#!/bin/sh\n"), Mode: 0755},
		{Path: "z.yaml", Content: []byte("z"), Mode: 0644},
	}
	e.ServiceNames = []string{"web", "db-0"}
	e.ServiceIdentities = map[string]ServiceIdentity{
		"db-0": {Workload: "team/StatefulSet/db", Ordinal: &zero, Container: "db"},
		"web":  {Workload: "team/Deployment/web", Container: "web"},
	}
	require.NoError(t, WriteHistory(dir, e))
	require.FileExists(t, filepath.Join(dir, "teachart-history", "12.json"))
	got, err := ReadHistory(dir, 12)
	require.NoError(t, err)
	require.Equal(t, e, got)

	got.Status = StatusDeployed
	require.NoError(t, WriteHistory(dir, got))
	again, err := ReadHistory(dir, 12)
	require.NoError(t, err)
	require.Equal(t, got, again)
	files, err := os.ReadDir(HistoryPath(dir))
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestHistoryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix permission bits")
	}
	parent := t.TempDir()
	control := filepath.Join(parent, "control")
	require.NoError(t, os.Mkdir(control, 0755))
	project := filepath.Join(parent, "project")
	dir := filepath.Join(project, ".teachart")
	mode := func(path string) os.FileMode {
		info, err := os.Stat(path)
		require.NoError(t, err)
		return info.Mode().Perm()
	}
	for i := range 2 {
		if i == 1 {
			require.NoError(t, os.Chmod(dir, 0755))
			require.NoError(t, os.Chmod(HistoryPath(dir), 0755))
			require.NoError(t, os.Chmod(revisionPath(dir, 1), 0644))
		}
		require.NoError(t, WriteHistory(dir, historyEntry(1, OperationInstall, StatusPending)))
		require.Equal(t, mode(control), mode(project))
		require.Equal(t, os.FileMode(0700), mode(dir))
		require.Equal(t, os.FileMode(0700), mode(HistoryPath(dir)))
		require.Equal(t, os.FileMode(0600), mode(revisionPath(dir, 1)))
	}
}

func TestEnsureTempDir(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	require.ErrorContains(t, EnsureTempDir(file), "expected a directory")

	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix permission bits")
	}
	control, project := filepath.Join(parent, "control"), filepath.Join(parent, "project")
	require.NoError(t, os.Mkdir(control, 0755))
	require.NoError(t, EnsureTempDir(filepath.Join(project, ".teachart")+"/"))
	want, err := os.Stat(control)
	require.NoError(t, err)
	got, err := os.Stat(project)
	require.NoError(t, err)
	require.Equal(t, want.Mode(), got.Mode())

	target, link := filepath.Join(parent, "target"), filepath.Join(parent, "link")
	require.NoError(t, os.Mkdir(target, 0755))
	require.NoError(t, os.Symlink(target, link))
	for _, ensure := range []func() error{
		func() error { return EnsureTempDir(link) },
		func() error { return Write(link, validRelease(1)) },
	} {
		require.NoError(t, os.Chmod(target, 0755))
		require.NoError(t, ensure())
		info, err := os.Stat(target)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0700), info.Mode().Perm())
	}
}

func TestReadInvalidHistory(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadHistory(dir, 1)
	require.ErrorIs(t, err, ErrRevisionNotFound)

	require.NoError(t, WriteHistory(dir, historyEntry(1, OperationInstall, StatusDeployed)))
	data, err := os.ReadFile(revisionPath(dir, 1))
	require.NoError(t, err)
	valid := string(data)
	for _, tc := range []struct{ name, old, new, want string }{
		{"corrupt", `{"schemaVersion"`, `{schemaVersion`, "decode"},
		{"trailing data", valid, valid + "{}", "decode"},
		{"newer format", `{"schemaVersion":1,"operation":"install"`, `{"schemaVersion":2,"operation":7`, "unsupported schemaVersion 2"},
		{"newer release", `"release":{"schemaVersion":1`, `"release":{"schemaVersion":2`, "unsupported release schemaVersion 2"},
		{"other revision", `"revision":1`, `"revision":4`, "revision 4"},
		{"invalid release", `"project":"demo"`, `"project":""`, "project is required"},
		{"absolute path", `"path":"compose.yaml"`, `"path":"/compose.yaml"`, "not inside the temp directory"},
		{"parent path", `"path":"compose.yaml"`, `"path":"../compose.yaml"`, "not inside the temp directory"},
		{"unknown status", `"status":"deployed"`, `"status":"superseded"`, "unknown status"},
		{"unknown operation", `"operation":"install"`, `"operation":"other"`, "unknown operation"},
		{"rollback without target", `"operation":"install"`, `"operation":"rollback"`, "target"},
		{"compose file", `"composeFiles":["compose.yaml"]`, `"composeFiles":["other.yaml"]`, "other.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, valid, tc.old)
			require.NoError(t, os.WriteFile(revisionPath(dir, 1), []byte(strings.Replace(valid, tc.old, tc.new, 1)), 0600))
			_, err := ReadHistory(dir, 1)
			require.ErrorContains(t, err, revisionPath(dir, 1))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestWriteInvalidHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".teachart")
	require.Error(t, WriteHistory(dir, nil))
	e := historyEntry(1, OperationInstall, StatusSuperseded)
	require.ErrorContains(t, WriteHistory(dir, e), "unknown status")
	e = historyEntry(0, OperationInstall, StatusPending)
	require.ErrorContains(t, WriteHistory(dir, e), "revision")
	require.NoDirExists(t, dir)
}

func TestLoadHistory(t *testing.T) {
	dir := t.TempDir()
	h := loadHistory(t, dir)
	require.Empty(t, h.Entries)
	require.Empty(t, h.Unreadable)

	corruptHistory(t, dir, 9)
	corruptHistory(t, dir, 11)
	for _, name := range []string{"0.json", "-1.json", "01.json", "x.json", "3", "3.json.123", "3.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(HistoryPath(dir), name), nil, 0600))
	}
	h = loadHistory(t, dir,
		historyEntry(2, OperationInstall, StatusDeployed),
		historyEntry(10, OperationUpgrade, StatusDeployed),
	)
	require.Len(t, h.Entries, 2)
	require.Equal(t, 10, h.Entries[0].Release.Revision)
	require.Equal(t, 2, h.Entries[1].Release.Revision)
	require.Len(t, h.Unreadable, 2)
	require.Equal(t, 11, h.Unreadable[0].Revision)
	require.Equal(t, 9, h.Unreadable[1].Revision)
	require.ErrorContains(t, h.Unreadable[0].Err, revisionPath(dir, 11))
}

func TestHistoryStatus(t *testing.T) {
	h := &History{}
	current := historyEntry(2, OperationUpgrade, StatusDeployed)
	restarted := historyEntry(2, OperationInstall, StatusFailed)
	restarted.Release.UpdatedAt = restarted.Release.UpdatedAt.Add(time.Second)
	for _, tc := range []struct {
		name    string
		entry   *HistoryEntry
		current *Release
		want    Status
	}{
		{"current", current, &current.Release, StatusDeployed},
		{"killed after the record", historyEntry(2, OperationUpgrade, StatusPending), &current.Release, StatusDeployed},
		{"replaced", historyEntry(1, OperationInstall, StatusDeployed), &current.Release, StatusSuperseded},
		{"without a record", current, nil, StatusSuperseded},
		{"failed", historyEntry(3, OperationUpgrade, StatusFailed), &current.Release, StatusFailed},
		{"pending", historyEntry(3, OperationUpgrade, StatusPending), &current.Release, StatusPending},
		{"same revision of another install", restarted, &current.Release, StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, h.Status(tc.entry, tc.current))
		})
	}
}

func TestHistoryTargets(t *testing.T) {
	install := historyEntry(1, OperationInstall, StatusDeployed)
	second := historyEntry(2, OperationUpgrade, StatusDeployed)
	failed := historyEntry(3, OperationUpgrade, StatusFailed)
	restarted := historyEntry(1, OperationInstall, StatusFailed)
	restarted.Release.UpdatedAt = historyStart.Add(100 * time.Hour)
	oldRecord := validRelease(5)
	oldRecord.UpdatedAt = historyStart
	for _, tc := range []struct {
		name         string
		entries      []*HistoryEntry
		current      *Release
		latestFailed int
		target       int
	}{
		{"empty", nil, nil, 0, 0},
		{"record without history", nil, oldRecord, 0, 0},
		{"only one", []*HistoryEntry{install}, &install.Release, 0, 0},
		{"previous", []*HistoryEntry{install, second}, &second.Release, 0, 1},
		{"skips failed", []*HistoryEntry{install, second, failed, historyEntry(4, OperationUpgrade, StatusDeployed)}, &historyEntry(4, OperationUpgrade, StatusDeployed).Release, 0, 2},
		{"failed upgrade", []*HistoryEntry{install, second, failed}, &second.Release, 3, 2},
		{"interrupted upgrade", []*HistoryEntry{install, second, historyEntry(3, OperationUpgrade, StatusPending)}, &second.Release, 3, 2},
		{"killed after the record", []*HistoryEntry{install, historyEntry(2, OperationUpgrade, StatusPending)}, &second.Release, 0, 1},
		{"failed rollback", []*HistoryEntry{install, second, rollbackEntry(3, 1, StatusFailed)}, &second.Release, 3, 1},
		{"failed rollback without target", []*HistoryEntry{second, rollbackEntry(3, 1, StatusFailed)}, &second.Release, 3, 0},
		{"failed first install", []*HistoryEntry{restarted}, nil, 1, 0},
		{"failed upgrade of an old record", []*HistoryEntry{historyEntry(6, OperationUpgrade, StatusFailed)}, oldRecord, 6, 0},
		{"failed install over an old record", []*HistoryEntry{restarted}, oldRecord, 1, 0},
		{"failed install at the same revision", []*HistoryEntry{restarted}, &install.Release, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := loadHistory(t, t.TempDir(), tc.entries...)
			latest := h.LatestFailed(tc.current)
			if tc.latestFailed == 0 {
				require.Nil(t, latest)
			} else {
				require.NotNil(t, latest)
				require.Equal(t, tc.latestFailed, latest.Release.Revision)
			}
			target, err := h.DefaultTarget(tc.current)
			if tc.target == 0 {
				require.ErrorIs(t, err, ErrNoRollbackTarget)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.target, target.Release.Revision)
		})
	}
}

func TestHistoryUnreadableTarget(t *testing.T) {
	dir := t.TempDir()
	corruptHistory(t, dir, 2)
	current := historyEntry(3, OperationUpgrade, StatusDeployed)
	h := loadHistory(t, dir, historyEntry(1, OperationInstall, StatusDeployed), current)
	_, err := h.DefaultTarget(&current.Release)
	require.ErrorContains(t, err, revisionPath(dir, 2))
	_, err = h.Target(2, &current.Release)
	require.ErrorContains(t, err, revisionPath(dir, 2))
	target, err := h.Target(1, &current.Release)
	require.NoError(t, err)
	require.Equal(t, 1, target.Release.Revision)

	h = loadHistory(t, dir, rollbackEntry(4, 2, StatusFailed))
	_, err = h.DefaultTarget(&current.Release)
	require.ErrorContains(t, err, revisionPath(dir, 2))

	corruptHistory(t, dir, 3)
	h = loadHistory(t, dir, historyEntry(4, OperationUpgrade, StatusFailed))
	_, err = h.DefaultTarget(&current.Release)
	require.ErrorContains(t, err, revisionPath(dir, 3))
}

func TestHistoryExplicitTarget(t *testing.T) {
	current := historyEntry(2, OperationUpgrade, StatusDeployed)
	h := loadHistory(t, t.TempDir(),
		historyEntry(1, OperationInstall, StatusDeployed), current,
		historyEntry(3, OperationUpgrade, StatusFailed), historyEntry(4, OperationUpgrade, StatusPending),
	)
	for _, revision := range []int{1, 2} {
		target, err := h.Target(revision, &current.Release)
		require.NoError(t, err)
		require.Equal(t, revision, target.Release.Revision)
	}
	for _, revision := range []int{3, 4} {
		_, err := h.Target(revision, &current.Release)
		require.ErrorIs(t, err, ErrRevisionNotDeployed)
	}
	for _, revision := range []int{-1, 0, 99} {
		_, err := h.Target(revision, &current.Release)
		require.ErrorIs(t, err, ErrRevisionNotFound)
	}
}

func TestHistoryRevisionNumbers(t *testing.T) {
	first := historyEntry(1, OperationInstall, StatusDeployed)
	failedInstall := historyEntry(1, OperationInstall, StatusFailed)
	for _, tc := range []struct {
		name          string
		entries       []*HistoryEntry
		unreadable    int
		current       *Release
		next, install int
	}{
		{"empty", nil, 0, nil, 1, 1},
		{"record without history", nil, 0, validRelease(5), 6, 1},
		{"failed first install", []*HistoryEntry{failedInstall}, 0, nil, 2, 1},
		{"interrupted first install", []*HistoryEntry{historyEntry(1, OperationInstall, StatusPending)}, 0, nil, 2, 1},
		{"failed install over an old record", []*HistoryEntry{failedInstall}, 0, validRelease(5), 6, 6},
		{"deployed", []*HistoryEntry{first}, 0, &first.Release, 2, 2},
		{"deployed without a record", []*HistoryEntry{first}, 0, nil, 2, 2},
		{"failed upgrade", []*HistoryEntry{first, historyEntry(2, OperationUpgrade, StatusFailed)}, 0, &first.Release, 3, 3},
		{"unreadable", []*HistoryEntry{failedInstall}, 7, nil, 8, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.unreadable > 0 {
				corruptHistory(t, dir, tc.unreadable)
			}
			h := loadHistory(t, dir, tc.entries...)
			require.Equal(t, tc.next, h.NextRevision(tc.current))
			require.Equal(t, tc.install, h.NextInstallRevision(tc.current))
		})
	}
}

func TestHistoryRetention(t *testing.T) {
	deployed := func(revision int) *HistoryEntry { return historyEntry(revision, OperationUpgrade, StatusDeployed) }
	failed := func(revision int) *HistoryEntry { return historyEntry(revision, OperationUpgrade, StatusFailed) }
	for _, tc := range []struct {
		name       string
		count      int
		override   []*HistoryEntry
		unreadable []int
		current    int
		want       []int
	}{
		{"within the limit", 10, nil, nil, 10, []int{10, 9, 8, 7, 6, 5, 4, 3, 2, 1}},
		{"oldest successful", 12, nil, nil, 12, []int{12, 11, 10, 9, 8, 7, 6, 5, 4, 3}},
		{"failed first", 12, []*HistoryEntry{failed(5), failed(8), failed(10)}, nil, 12, []int{12, 11, 10, 9, 7, 6, 4, 3, 2, 1}},
		{"failed and then successful", 12, []*HistoryEntry{historyEntry(5, OperationUpgrade, StatusPending)}, nil, 12, []int{12, 11, 10, 9, 8, 7, 6, 4, 3, 2}},
		{"current and latest", 12, []*HistoryEntry{
			failed(2), failed(3), failed(4), failed(5), failed(6), failed(7), failed(8), failed(9), failed(10), failed(11), failed(12),
		}, nil, 1, []int{12, 11, 10, 9, 8, 7, 6, 5, 4, 1}},
		{"target of a failed rollback", 12, []*HistoryEntry{rollbackEntry(12, 1, StatusFailed)}, nil, 11, []int{12, 11, 10, 9, 8, 7, 6, 5, 4, 1}},
		{"unreadable", 12, []*HistoryEntry{failed(6)}, []int{1}, 12, []int{12, 11, 10, 9, 8, 7, 5, 4, 3, 2}},
		{"unreadable current and latest", 12, nil, []int{1, 12}, 1, []int{12, 11, 10, 9, 8, 7, 6, 5, 4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for revision := 1; revision <= tc.count; revision++ {
				require.NoError(t, WriteHistory(dir, deployed(revision)))
			}
			loadHistory(t, dir, tc.override...)
			for _, revision := range tc.unreadable {
				corruptHistory(t, dir, revision)
			}
			current := &deployed(tc.current).Release
			for range 2 {
				require.NoError(t, PruneHistory(dir, current))
				require.Equal(t, tc.want, historyRevisions(t, dir))
			}
		})
	}
	require.NoError(t, PruneHistory(t.TempDir(), nil))
}

func TestFailedWritePreservesHistory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, WriteHistory(dir, historyEntry(1, OperationInstall, StatusDeployed)))
	bad := historyEntry(1, OperationInstall, StatusDeployed)
	bad.Release.Values = map[string]any{"bad": make(chan int)}
	require.Error(t, WriteHistory(dir, bad))
	files, err := os.ReadDir(HistoryPath(dir))
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "1.json", files[0].Name())
	_, err = ReadHistory(dir, 1)
	require.NoError(t, err)
}
