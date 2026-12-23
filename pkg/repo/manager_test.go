// Copyright © 2026 TeaChart Authors

package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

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
