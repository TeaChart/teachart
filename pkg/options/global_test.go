// Copyright © 2026 TeaChart Authors

package options

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func requireXDG(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("XDG directories are not used on " + runtime.GOOS)
	}
}

func testUserDir(t *testing.T, env, fallback, sub string, resolve func() (string, error)) {
	t.Helper()
	requireXDG(t)
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	for value, want := range map[string]string{
		xdg:           filepath.Join(xdg, sub),
		"":            filepath.Join(home, fallback, sub),
		"relative":    filepath.Join(home, fallback, sub),
		"./relative":  filepath.Join(home, fallback, sub),
		"../relative": filepath.Join(home, fallback, sub),
	} {
		t.Setenv(env, value)
		dir, err := resolve()
		require.NoError(t, err)
		require.Equal(t, want, dir, "%s=%q", env, value)
	}
	require.NoError(t, os.Unsetenv(env))
	dir, err := resolve()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, fallback, sub), dir)
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	require.Empty(t, entries)

	t.Setenv("HOME", "relative")
	_, err = resolve()
	require.ErrorContains(t, err, "not an absolute path")
	t.Setenv("HOME", "")
	_, err = resolve()
	require.ErrorContains(t, err, "cannot determine the user directory")
	t.Setenv(env, xdg)
	dir, err = resolve()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(xdg, sub), dir)
}

func TestRepoRootDir(t *testing.T) {
	g := NewGlobalOptions("custom")
	testUserDir(t, "XDG_DATA_HOME", ".local/share", "teachart/repos", g.RepoRootDir)
}

func TestDependencyCacheDir(t *testing.T) {
	g := NewGlobalOptions("custom")
	testUserDir(t, "XDG_CACHE_HOME", ".cache", "teachart/deps", g.DependencyCacheDir)
}

func TestWindowsUserDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows")
	}
	g := NewGlobalOptions("custom")
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir, err := g.RepoRootDir()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(local, "teachart", "repos"), dir)
	dir, err = g.DependencyCacheDir()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(local, "teachart", "deps"), dir)
	t.Setenv("LOCALAPPDATA", "")
	_, err = g.RepoRootDir()
	require.ErrorContains(t, err, "%LOCALAPPDATA%")
}

func TestLegacyRepoRootDir(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(filepath.Dir(exe), "custom"), NewGlobalOptions("custom").LegacyRepoRootDir())
	require.Empty(t, NewGlobalOptions("").LegacyRepoRootDir())
}
