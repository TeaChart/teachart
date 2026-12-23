// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage"
	"github.com/stretchr/testify/require"
)

func TestDependencyAuth(t *testing.T) {
	auth := &http.BasicAuth{Username: "user"}
	source := DependencySource{Origin: "https://git.example.org/org/parent", Auth: auth}
	require.Same(t, auth, source.authFor("https://git.example.org/org/child"))
	for _, remote := range []string{
		"https://git.example.org.other.org/child",
		"https://git.example.org:8443/child",
		"ssh://git@git.example.org/org/child",
		"file:///local/child",
	} {
		require.Nil(t, source.authFor(remote))
	}
	source.Origin = ""
	require.Nil(t, source.authFor("https://git.example.org/org/child"))
	_, _, err := source.Fetch(t.Context(), t.TempDir(), "https://user:test-secret@git.example.org/child", "v1")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "test-secret")
}

func TestRepoSSHAuthError(t *testing.T) {
	for _, msg := range []string{
		"ssh: unable to authenticate, attempted methods [none publickey]",
		"ssh: handshake failed: ssh: unable to authenticate",
		"ssh: handshake failed: unable to authenticate",
		"ssh: handshake failed: ssh: disconnect, reason 2: Too many authentication failures",
	} {
		err := fmt.Errorf("fetch: %w", errors.New(msg))
		require.True(t, isAuthError(err))
		require.False(t, shouldFetchHistory(t.Context(), err))
	}
	require.False(t, isAuthError(errors.New("ssh: handshake failed: unexpected EOF")))
}

func TestRepoHistoryFallback(t *testing.T) {
	require.False(t, shouldFetchHistory(t.Context(), nil))
	for _, err := range []error{
		git.ErrExactSHA1NotSupported, errors.New("upload-pack: not our ref abc"),
		errors.New("want abc not valid"), errors.New("Server does not allow request for unadvertised object"),
	} {
		require.True(t, shouldFetchHistory(t.Context(), fmt.Errorf("fetch: %w", err)))
	}
	for _, err := range []error{
		errors.New("connection reset by peer"), errors.New("unexpected EOF"),
		transport.ErrAuthenticationRequired, transport.ErrAuthorizationFailed,
		transport.ErrRepositoryNotFound, context.Canceled, context.DeadlineExceeded,
	} {
		require.False(t, shouldFetchHistory(t.Context(), fmt.Errorf("fetch: %w", err)))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, shouldFetchHistory(ctx, git.ErrExactSHA1NotSupported))
}

type failingIndexStore struct {
	storage.Storer
	writes int
	err    error
}

func (s *failingIndexStore) SetIndex(idx *index.Index) error {
	s.writes++
	// go-git writes the index again after replacing the worktree files.
	if s.writes == 2 {
		return s.err
	}
	return s.Storer.SetIndex(idx)
}

type failingRefStore struct {
	storage.Storer
	err error
}

func (s *failingRefStore) SetReference(ref *plumbing.Reference) error {
	if err := s.Storer.SetReference(ref); err != nil {
		return err
	}
	if ref.Name() == plumbing.NewBranchReferenceName("main") {
		err := s.err
		s.err = nil
		return err
	}
	return nil
}

func TestRepoCheckoutRollback(t *testing.T) {
	for _, mode := range []string{"main", "detached", "commit", "ref-write", "ref-create"} {
		t.Run(mode, func(t *testing.T) {
			c := NewClient(t.TempDir(), NewClientOptions{})
			require.NoError(t, c.Init("file:///unused"))
			w, err := c.gitRepo.Worktree()
			require.NoError(t, err)
			file := filepath.Join(c.Path(), "Chart.yaml")
			commit := func(content string) plumbing.Hash {
				t.Helper()
				require.NoError(t, os.WriteFile(file, []byte(content), 0644))
				_, err := w.Add("Chart.yaml")
				require.NoError(t, err)
				h, err := w.Commit(content, &git.CommitOptions{Author: &object.Signature{Name: "test", Email: "test@example.org", When: time.Unix(1, 0)}})
				require.NoError(t, err)
				return h
			}
			old := commit("name: old")
			next := commit("name: replacement")
			main := plumbing.NewBranchReferenceName("main")
			opts := CheckOutOptions{}
			hadMain := mode == "main" || mode == "ref-write"
			if hadMain {
				require.NoError(t, c.gitRepo.Storer.SetReference(plumbing.NewHashReference(main, old)))
				require.NoError(t, w.Checkout(&git.CheckoutOptions{Branch: main, Force: true}))
			} else {
				require.NoError(t, w.Checkout(&git.CheckoutOptions{Hash: old, Force: true}))
				require.NoError(t, c.gitRepo.Storer.RemoveReference(main))
				if mode == "commit" {
					opts.Commit = next.String()
					require.NoError(t, c.gitRepo.Storer.SetReference(plumbing.NewHashReference(plumbing.Master, old)))
				}
			}
			require.NoError(t, c.gitRepo.Storer.SetReference(plumbing.NewHashReference(c.remoteRef("main"), next)))
			before, err := c.gitRepo.Reference(plumbing.HEAD, false)
			require.NoError(t, err)
			failure := errors.New("index write failed")
			want := "name: old"
			if mode == "ref-write" || mode == "ref-create" {
				failure = errors.New("ref write failed")
				c.gitRepo.Storer = &failingRefStore{Storer: c.gitRepo.Storer, err: failure}
				want = "name: local-edit"
				require.NoError(t, os.WriteFile(file, []byte(want), 0644))
			} else {
				c.gitRepo.Storer = &failingIndexStore{Storer: c.gitRepo.Storer, err: failure}
			}
			require.Same(t, failure, c.Checkout(t.Context(), nil, opts))
			after, err := c.gitRepo.Reference(plumbing.HEAD, false)
			require.NoError(t, err)
			require.Equal(t, before, after)
			head, err := c.HeadCommit()
			require.NoError(t, err)
			require.Equal(t, old.String(), head)
			if mode == "commit" {
				ref, err := c.gitRepo.Reference(plumbing.Master, false)
				require.NoError(t, err)
				require.Equal(t, old, ref.Hash())
			}
			ref, err := c.gitRepo.Reference(main, false)
			if hadMain {
				require.NoError(t, err)
				require.Equal(t, old, ref.Hash())
			} else {
				require.ErrorIs(t, err, plumbing.ErrReferenceNotFound)
			}
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			require.Equal(t, want, string(data))
		})
	}
}

func TestRepoOwnerCleanup(t *testing.T) {
	root := t.TempDir()
	m := NewManager(root, "")
	require.NoError(t, os.Mkdir(filepath.Join(root, "demo"), 0755))
	exited := exec.Command("git", "version")
	require.NoError(t, exited.Run())
	dead := strconv.Itoa(exited.ProcessState.Pid())
	for _, prefix := range []string{".tmp-demo-", ".old-.tmp-demo-"} {
		for _, tc := range []struct {
			suffix, marker string
			age            time.Duration
			keep           bool
		}{
			{"dead", dead, 0, false},
			{"live", strconv.Itoa(os.Getpid()), 2 * time.Hour, true},
			{"new", "", 0, true},
			{"stale", "", 2 * time.Minute, false},
			{"partial", "invalid", 0, true},
			{"invalid", "invalid", 2 * time.Minute, false},
		} {
			path := filepath.Join(root, prefix+tc.suffix)
			require.NoError(t, os.Mkdir(path, 0755))
			if tc.marker != "" {
				require.NoError(t, os.WriteFile(filepath.Join(path, ownerFile), []byte(tc.marker), 0600))
			}
			stamp := time.Now().Add(-tc.age)
			require.NoError(t, os.Chtimes(path, stamp, stamp))
			_, err := m.Add(t.Context(), "demo", "file:///unused", AddOptions{})
			require.ErrorIs(t, err, ErrRepoExists)
			if tc.keep {
				require.DirExists(t, path)
			} else {
				require.NoDirExists(t, path)
			}
		}
	}
}

func TestRepoCaseDetection(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "123"), 0755))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Equal(t, runtime.GOOS == "windows" || runtime.GOOS == "darwin", caseInsensitive(root, entries))
	require.NoError(t, os.Mkdir(filepath.Join(root, "Demo"), 0755))
	err = os.Mkdir(filepath.Join(root, "dEMO"), 0755)
	if err != nil {
		require.ErrorIs(t, err, os.ErrExist)
	}
	ignoreCase := err != nil
	entries, err = os.ReadDir(root)
	require.NoError(t, err)
	require.Equal(t, ignoreCase, caseInsensitive(root, entries))
}

func TestRepoRecoverDeadOwnerBackup(t *testing.T) {
	root := t.TempDir()
	backup := filepath.Join(root, ".old-.tmp-demo-123")
	require.NoError(t, os.MkdirAll(filepath.Join(backup, "repo"), 0755))
	exited := exec.Command("git", "version")
	require.NoError(t, exited.Run())
	pid := strconv.Itoa(exited.ProcessState.Pid())
	require.NoError(t, os.WriteFile(filepath.Join(backup, ownerFile), []byte(pid), 0600))
	_, err := NewManager(root, "").Add(t.Context(), "demo", "file:///unused", AddOptions{})
	require.ErrorIs(t, err, ErrRepoExists)
	require.DirExists(t, filepath.Join(root, "demo"))
	require.NoDirExists(t, backup)
}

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
	root := filepath.Join(t.TempDir(), "repos")
	require.NoError(t, os.Mkdir(root, 0755))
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
