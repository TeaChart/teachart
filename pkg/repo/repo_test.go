// Copyright © 2026 TeaChart Authors

package repo

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/stretchr/testify/require"
)

func TestRepoTempOwnership(t *testing.T) {
	for _, prefix := range []string{".tmp-", ".old-.tmp-"} {
		dir := prefix + "my-chart-123"
		for _, ignoreCase := range []bool{false, true} {
			owned, backup := matchRepoTemp(dir, "my-chart", ignoreCase)
			require.True(t, owned)
			require.Equal(t, prefix == ".old-.tmp-", backup)
			owned, _ = matchRepoTemp(dir, "my", ignoreCase)
			require.False(t, owned)
			owned, backup = matchRepoTemp(dir, "My-Chart", ignoreCase)
			require.Equal(t, ignoreCase, owned)
			require.Equal(t, ignoreCase && prefix == ".old-.tmp-", backup)
		}
	}
}

func TestRepoRemoveMixedCaseBackup(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "demo"), 0755))
	backup := filepath.Join(root, ".old-.tmp-Demo-123")
	require.NoError(t, os.Mkdir(backup, 0755))
	_, statErr := os.Stat(filepath.Join(root, "Demo"))
	require.NoError(t, NewManager(root, "").Remove("demo"))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	if os.IsNotExist(statErr) {
		require.Len(t, entries, 1)
		require.DirExists(t, backup)
	} else {
		require.NoError(t, statErr)
		require.Empty(t, entries)
	}
}

func TestRepoReplaceRestoresCheckout(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "demo")
	require.NoError(t, os.Mkdir(dest, 0755))
	chart := filepath.Join(dest, "Chart.yaml")
	require.NoError(t, os.WriteFile(chart, []byte("name: original"), 0644))
	require.ErrorIs(t, replaceRepo(filepath.Join(root, ".tmp-demo-missing"), dest), os.ErrNotExist)
	data, err := os.ReadFile(chart)
	require.NoError(t, err)
	require.Equal(t, "name: original", string(data))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestRepoAuth(t *testing.T) {
	opts := AuthOptions{}
	auth, err := opts.AuthMethod()
	require.NoError(t, err)
	require.Nil(t, auth)
	opts.Username = "test"
	auth, err = opts.AuthMethod()
	require.NoError(t, err)
	require.IsType(t, &http.BasicAuth{}, auth)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	opts.PrivateKeyPath = filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(opts.PrivateKeyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600))
	auth, err = opts.AuthMethod()
	require.NoError(t, err)
	require.IsType(t, &ssh.PublicKeys{}, auth)
}

func TestRepoAmbiguousCommit(t *testing.T) {
	c := NewClient(t.TempDir(), NewClientOptions{})
	require.NoError(t, c.Init("file:///unused"))
	w, err := c.gitRepo.Worktree()
	require.NoError(t, err)
	seen := make(map[string]bool)
	for i := range 17 {
		hash, err := w.Commit(strconv.Itoa(i), &git.CommitOptions{
			Author:            &object.Signature{Name: "test", Email: "test@example.org", When: time.Unix(1, 0)},
			AllowEmptyCommits: true,
		})
		require.NoError(t, err)
		prefix := hash.String()[:1]
		if seen[prefix] {
			err := c.Checkout(t.Context(), nil, CheckOutOptions{Commit: prefix})
			require.ErrorIs(t, err, ErrInvalidCommit)
			return
		}
		seen[prefix] = true
	}
}
