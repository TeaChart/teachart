// Copyright © 2026 TeaChart Authors

package repo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage"
	"github.com/stretchr/testify/require"
)

func TestAdvertisedBranch(t *testing.T) {
	hash := plumbing.NewHash("1111111111111111111111111111111111111111")
	for _, tc := range []struct {
		name, head string
		refs       []string
		want       string
	}{
		{"declared", "refs/heads/develop", []string{"refs/heads/develop", "refs/heads/main"}, "develop"},
		{"nested", "refs/heads/release/1.0", []string{"refs/heads/release/1.0"}, "release/1.0"},
		{"missing target", "refs/heads/absent", []string{"refs/heads/main", "refs/heads/other"}, "main"},
		{"tag target", "refs/tags/v1", []string{"refs/heads/main", "refs/tags/v1"}, "main"},
		{"undeclared", "", []string{"refs/heads/main"}, "main"},
		{"none", "", []string{"refs/heads/other", "refs/tags/main"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refs []*plumbing.Reference
			if tc.head != "" {
				refs = append(refs, plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.ReferenceName(tc.head)))
			}
			for _, name := range tc.refs {
				refs = append(refs, plumbing.NewHashReference(plumbing.ReferenceName(name), hash))
			}
			require.Equal(t, tc.want, advertisedBranch(refs))
		})
	}
}

func commitChart(t *testing.T, c *Client, content string) plumbing.Hash {
	t.Helper()
	w, err := c.gitRepo.Worktree()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.Path(), "Chart.yaml"), []byte(content), 0644))
	_, err = w.Add("Chart.yaml")
	require.NoError(t, err)
	hash, err := w.Commit(content, &git.CommitOptions{Author: &object.Signature{Name: "test", Email: "test@example.org", When: time.Unix(1, 0)}})
	require.NoError(t, err)
	return hash
}

func localRefs(t *testing.T, c *Client) map[string]string {
	t.Helper()
	iter, err := c.gitRepo.Storer.IterReferences()
	require.NoError(t, err)
	refs := make(map[string]string)
	require.NoError(t, iter.ForEach(func(ref *plumbing.Reference) error {
		refs[ref.Name().String()] = ref.Strings()[1]
		return nil
	}))
	return refs
}

func TestCheckoutRollbackRestoresBlockingBranch(t *testing.T) {
	for _, tc := range []struct{ from, to string }{{"release", "release/1.0"}, {"release/1.0", "release"}} {
		t.Run(tc.to, func(t *testing.T) {
			c := NewClient(t.TempDir(), NewClientOptions{})
			require.NoError(t, c.Init("file:///unused"))
			old := commitChart(t, c, "name: old")
			next := commitChart(t, c, "name: new")
			w, err := c.gitRepo.Worktree()
			require.NoError(t, err)
			branch := plumbing.NewBranchReferenceName(tc.from)
			store := c.gitRepo.Storer
			require.NoError(t, store.SetReference(plumbing.NewHashReference(branch, old)))
			require.NoError(t, w.Checkout(&git.CheckoutOptions{Branch: branch, Force: true}))
			require.NoError(t, store.SetReference(plumbing.NewHashReference(c.remoteRef(tc.to), next)))
			require.NoError(t, store.SetReference(plumbing.NewSymbolicReference(plumbing.NewRemoteHEADReferenceName(c.remoteName), c.remoteRef(tc.to))))
			before := localRefs(t, c)
			failure := errors.New("index write failed")
			c.gitRepo.Storer = &failingIndexStore{Storer: store, err: failure}
			require.ErrorIs(t, c.Checkout(t.Context(), nil, CheckOutOptions{}), failure)
			require.Equal(t, before, localRefs(t, c))
			data, err := os.ReadFile(filepath.Join(c.Path(), "Chart.yaml"))
			require.NoError(t, err)
			require.Equal(t, "name: old", string(data))
			c.gitRepo.Storer = store
			require.NoError(t, c.Checkout(t.Context(), nil, CheckOutOptions{}))
			version, err := c.CurrentVersion()
			require.NoError(t, err)
			require.Equal(t, tc.to, version)
		})
	}
}

type failingRecordStore struct {
	storage.Storer
	err error
}

func (s *failingRecordStore) SetReference(ref *plumbing.Reference) error {
	if ref.Type() == plumbing.SymbolicReference && s.err != nil {
		err := s.err
		s.err = nil
		return err
	}
	return s.Storer.SetReference(ref)
}

func TestSyncFailureKeepsDefaultBranch(t *testing.T) {
	remote := NewClient(t.TempDir(), NewClientOptions{})
	require.NoError(t, remote.Init("file:///unused"))
	remoteStore := remote.gitRepo.Storer
	setDefault := func(name string, hash plumbing.Hash) {
		t.Helper()
		branch := plumbing.NewBranchReferenceName(name)
		require.NoError(t, remoteStore.SetReference(plumbing.NewHashReference(branch, hash)))
		require.NoError(t, remoteStore.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branch)))
	}
	setDefault("release", commitChart(t, remote, "name: old"))
	require.NoError(t, remoteStore.RemoveReference(plumbing.Master))

	c := NewClient(t.TempDir(), NewClientOptions{})
	require.NoError(t, c.Init(remote.Path()))
	require.NoError(t, c.Sync(t.Context(), nil))
	require.NoError(t, c.Checkout(t.Context(), nil, CheckOutOptions{}))
	before := localRefs(t, c)
	require.Equal(t, "refs/remotes/origin/release", before["refs/remotes/origin/HEAD"][len("ref: "):])

	next := commitChart(t, remote, "name: new")
	require.NoError(t, remoteStore.RemoveReference("refs/heads/release"))
	setDefault("release/1.0", next)

	object := filepath.Join(remote.Path(), ".git", "objects", next.String()[:2], next.String()[2:])
	require.NoError(t, os.Rename(object, object+".hidden"))
	require.Error(t, c.Sync(t.Context(), nil))
	require.Equal(t, before, localRefs(t, c))
	require.NoError(t, os.Rename(object+".hidden", object))

	store := c.gitRepo.Storer
	failure := errors.New("record write failed")
	c.gitRepo.Storer = &failingRecordStore{Storer: store, err: failure}
	require.ErrorIs(t, c.Sync(t.Context(), nil), failure)
	require.Equal(t, before, localRefs(t, c))
	c.gitRepo.Storer = store

	require.NoError(t, c.Sync(t.Context(), nil))
	require.NoError(t, c.Checkout(t.Context(), nil, CheckOutOptions{}))
	version, err := c.CurrentVersion()
	require.NoError(t, err)
	require.Equal(t, "release/1.0", version)
}
