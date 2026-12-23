// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"
)

func newDependencyRemote(t *testing.T) string {
	t.Helper()
	c := NewClient(t.TempDir(), NewClientOptions{})
	require.NoError(t, c.Init("file:///unused"))
	w, err := c.gitRepo.Worktree()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(c.Path(), "templates", "nested"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(c.Path(), "templates", "nested", "app.yaml"), []byte("services: {}"), 0644))
	_, err = w.Add("templates")
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink("templates", filepath.Join(c.Path(), "link")))
		_, err = w.Add("link")
		require.NoError(t, err)
	}
	for _, version := range []string{"v1", "v2"} {
		hash := commitChart(t, c, "name: "+version)
		require.NoError(t, c.gitRepo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName(version), hash)))
	}
	path := "/" + strings.TrimPrefix(filepath.ToSlash(c.Path()), "/")
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func dependencyCachePath(cache, remote string) string {
	return filepath.Join(cache, fmt.Sprintf("%x", sha256.Sum256([]byte(remote))))
}

func setTempDir(t *testing.T, dir string) {
	t.Helper()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
}

func requireChart(t *testing.T, dir, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "Chart.yaml"))
	require.NoError(t, err)
	require.Equal(t, want, string(data))
}

func TestDependencyFetchIsolation(t *testing.T) {
	remote, cache, temp := newDependencyRemote(t), t.TempDir(), t.TempDir()
	setTempDir(t, temp)
	v1, cleanupV1, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.NoError(t, err)
	v2, cleanupV2, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v2")
	require.NoError(t, err)
	require.NotEqual(t, v1, v2)
	for dir, want := range map[string]string{v1: "name: v1", v2: "name: v2"} {
		requireChart(t, dir, want)
		require.NoDirExists(t, filepath.Join(dir, ".git"))
		data, err := os.ReadFile(filepath.Join(dir, "templates", "nested", "app.yaml"))
		require.NoError(t, err)
		require.Equal(t, "services: {}", string(data))
		if runtime.GOOS != "windows" {
			link, err := os.Readlink(filepath.Join(dir, "link"))
			require.NoError(t, err)
			require.Equal(t, "templates", link)
		}
	}
	cleanupV1()
	require.NoDirExists(t, v1)
	requireChart(t, v2, "name: v2")
	cleanupV2()

	dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "missing")
	require.ErrorContains(t, err, `checkout Git version "missing"`)
	require.Empty(t, dir)
	require.Nil(t, cleanup)
	entries, err := os.ReadDir(temp)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestDependencyCopyFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a Unix socket file")
	}
	remote, cache, temp := newDependencyRemote(t), t.TempDir(), t.TempDir()
	setTempDir(t, temp)
	_, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.NoError(t, err)
	cleanup()

	// go-git ignores sockets, and the name sorts after every file of the chart, so the copy fails last.
	// The path is relative because socket paths are limited to about 100 bytes.
	repoDir := dependencyCachePath(cache, remote)
	t.Chdir(repoDir)
	socket, err := net.Listen("unix", "z.sock")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, socket.Close()) })

	dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.ErrorContains(t, err, "copy Git dependency: unsupported file type")
	require.Empty(t, dir)
	require.Nil(t, cleanup)
	entries, err := os.ReadDir(temp)
	require.NoError(t, err)
	require.Empty(t, entries)
	require.NoFileExists(t, repoDir+".busy")
}

func TestDependencyMissingTempDir(t *testing.T) {
	remote, cache := newDependencyRemote(t), t.TempDir()
	setTempDir(t, filepath.Join(t.TempDir(), "missing"))
	dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Empty(t, dir)
	require.Nil(t, cleanup)
	require.NoFileExists(t, dependencyCachePath(cache, remote)+".busy")
}

func TestDependencyInitFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks")
	}
	remote, cache := newDependencyRemote(t), t.TempDir()
	repoDir := dependencyCachePath(cache, remote)
	require.NoError(t, os.Mkdir(repoDir, 0700))
	// The dangling link looks like a missing .git but cannot be created as a directory.
	require.NoError(t, os.Symlink("missing", filepath.Join(repoDir, ".git")))
	_, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.ErrorIs(t, err, os.ErrExist)
	require.Nil(t, cleanup)
	require.NoDirExists(t, repoDir)
	require.NoFileExists(t, repoDir+".busy")

	dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.NoError(t, err)
	defer cleanup()
	requireChart(t, dir, "name: v1")
}

func TestDependencyLock(t *testing.T) {
	held, other, cache := newDependencyRemote(t), newDependencyRemote(t), t.TempDir()
	repoDir := dependencyCachePath(cache, held)
	lock := flock.New(repoDir + ".lock")
	locked, err := lock.TryLock()
	require.NoError(t, err)
	require.True(t, locked)
	t.Cleanup(func() { require.NoError(t, lock.Unlock()) })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := DependencySource{}.Fetch(ctx, cache, held, "v1")
		done <- err
	}()

	dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, other, "v1")
	require.NoError(t, err)
	requireChart(t, dir, "name: v1")
	cleanup()

	expired, stop := context.WithTimeout(t.Context(), 4*cacheLockRetry)
	defer stop()
	dir, cleanup, err = DependencySource{}.Fetch(expired, cache, held, "v1")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, dir)
	require.Nil(t, cleanup)

	select {
	case err := <-done:
		require.Fail(t, "fetch did not wait for the lock", "%v", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Minute):
		require.Fail(t, "fetch ignored the cancellation")
	}
	require.NoDirExists(t, repoDir)

	require.NoError(t, lock.Unlock())
	dir, cleanup, err = DependencySource{}.Fetch(t.Context(), cache, held, "v2")
	require.NoError(t, err)
	requireChart(t, dir, "name: v2")
	cleanup()
	require.FileExists(t, repoDir+".lock")

	blocked := t.TempDir()
	require.NoError(t, os.Mkdir(dependencyCachePath(blocked, held)+".lock", 0755))
	_, cleanup, err = DependencySource{}.Fetch(t.Context(), blocked, held, "v1")
	require.ErrorContains(t, err, "lock Git dependency cache")
	require.Nil(t, cleanup)
	require.NoDirExists(t, dependencyCachePath(blocked, held))
}

func TestDependencyCacheRecovery(t *testing.T) {
	remote, cache := newDependencyRemote(t), t.TempDir()
	repoDir := dependencyCachePath(cache, remote)
	marker := repoDir + ".busy"
	fetch := func(version string) {
		t.Helper()
		dir, cleanup, err := DependencySource{}.Fetch(t.Context(), cache, remote, version)
		require.NoError(t, err)
		defer cleanup()
		requireChart(t, dir, "name: "+version)
		require.NoFileExists(t, marker)
	}
	fetch("v1")
	kept := filepath.Join(repoDir, ".git", "kept")
	require.NoError(t, os.WriteFile(kept, nil, 0600))
	fetch("v2")
	require.FileExists(t, kept)

	require.NoError(t, os.WriteFile(filepath.Join(repoDir, ".git", "config"), nil, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, ".git", "index"), []byte("DIRC"), 0600))
	_, _, err := DependencySource{}.Fetch(t.Context(), cache, remote, "v1")
	require.Error(t, err)
	require.NoFileExists(t, marker)

	require.NoError(t, os.WriteFile(marker, nil, 0600))
	fetch("v1")
	require.NoFileExists(t, kept)
}
