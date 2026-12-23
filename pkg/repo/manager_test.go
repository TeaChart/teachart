// Copyright © 2026 TeaChart Authors

package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalAccessError(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	for path, local := range map[string]bool{
		filepath.Join(dir, ".git", "index"): true,
		filepath.Join(root, "remote"):       false,
		dir + "-other":                      false,
	} {
		err := fmt.Errorf("fetch: %w", &os.PathError{Op: "open", Path: path, Err: os.ErrPermission})
		require.Equal(t, local, isLocalAccessError(dir, err), path)
		err = &os.LinkError{Op: "rename", Old: path, New: path, Err: os.ErrPermission}
		require.Equal(t, local, isLocalAccessError(dir, err), path)
	}
	inside := filepath.Join(dir, "Chart.yaml")
	require.False(t, isLocalAccessError(dir, &os.PathError{Op: "open", Path: inside, Err: errors.New("other")}))
	require.False(t, isLocalAccessError(dir, os.ErrPermission))
	require.False(t, isLocalAccessError(dir, nil))
}

func TestInterruptedReplacementHint(t *testing.T) {
	root := t.TempDir()
	m := NewManager(root, "")
	backup := filepath.Join(root, ".old-.tmp-demo-123")
	require.NoError(t, os.MkdirAll(filepath.Join(backup, "repo"), 0755))
	_, err := m.Update(t.Context(), "demo", nil)
	require.ErrorIs(t, err, ErrRepoNotFound)
	require.ErrorContains(t, err, "can be restored with `repo add demo URL`")

	require.NoError(t, os.Mkdir(filepath.Join(root, "demo"), 0755))
	stale := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(backup, stale, stale))
	_, err = m.Update(t.Context(), "demo", nil)
	require.ErrorIs(t, err, ErrRepoNotFound)
	require.NotContains(t, err.Error(), "can be restored")
	_, err = m.Add(t.Context(), "demo", "file:///unused", AddOptions{})
	require.ErrorIs(t, err, ErrRepoExists)
	require.NoDirExists(t, backup)
}
