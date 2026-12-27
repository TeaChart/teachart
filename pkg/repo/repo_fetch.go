// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/memory"
)

const (
	mainBranch = "main"

	allTags config.RefSpec = "+refs/tags/*:refs/tags/*"
)

func (c *Client) remoteRef(branch string) plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(c.remoteName, branch)
}

func (c *Client) recordedBranch() (plumbing.ReferenceName, error) {
	ref, err := c.gitRepo.Storer.Reference(plumbing.NewRemoteHEADReferenceName(c.remoteName))
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return c.remoteRef(mainBranch), nil
	}
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(ref.Target().String(), c.remoteRef("").String()) {
		return c.remoteRef(mainBranch), nil
	}
	return ref.Target(), nil
}

func advertisedBranch(refs []*plumbing.Reference) string {
	var head plumbing.ReferenceName
	branches := make(map[plumbing.ReferenceName]bool)
	for _, ref := range refs {
		if ref.Name() == plumbing.HEAD {
			head = ref.Target()
		} else if ref.Name().IsBranch() {
			branches[ref.Name()] = true
		}
	}
	if branches[head] {
		return head.Short()
	}
	if branches[plumbing.NewBranchReferenceName(mainBranch)] {
		return mainBranch
	}
	return ""
}

func (c *Client) Sync(ctx context.Context, auth transport.AuthMethod) error {
	refs, err := c.advertisedRefs(ctx, auth)
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return ErrNoVersion
	}
	if err != nil {
		return err
	}
	if err := c.validateTags(refs); err != nil {
		return err
	}
	if branch := advertisedBranch(refs); branch != "" {
		return c.fetchDefaultBranch(ctx, auth, branch, allTags)
	}
	if err := c.fetch(ctx, auth, false, allTags); err != nil {
		return err
	}
	_, err = c.GetLatestTag()
	if errors.Is(err, git.ErrTagNotFound) {
		return ErrNoVersion
	}
	if err != nil {
		return err
	}
	return c.gitRepo.Storer.RemoveReference(plumbing.NewRemoteHEADReferenceName(c.remoteName))
}

func (c *Client) fetchDefaultBranch(ctx context.Context, auth transport.AuthMethod, branch string, specs ...config.RefSpec) error {
	// The old default branch can block the new ref's path, but must survive a failed fetch.
	const fetched plumbing.ReferenceName = "refs/teachart/default-branch"
	source := plumbing.NewBranchReferenceName(branch)
	specs = append(specs, config.RefSpec("+"+source.String()+":"+fetched.String()))
	store := c.gitRepo.Storer
	defer func() { _ = store.RemoveReference(fetched) }()
	if err := c.fetch(ctx, auth, false, specs...); err != nil {
		return err
	}
	tip, err := store.Reference(fetched)
	if err != nil {
		return err
	}
	target := c.remoteRef(branch)
	undo, err := c.replaceRef(plumbing.NewHashReference(target, tip.Hash()))
	if err != nil {
		return err
	}
	record := plumbing.NewSymbolicReference(plumbing.NewRemoteHEADReferenceName(c.remoteName), target)
	if _, err := c.replaceRef(record); err != nil {
		undo()
		return err
	}
	return nil
}

// replaceRef also removes refs that cannot coexist with ref, such as release and release/1.0.
// On error the previous refs are already restored; undo restores them after a success.
func (c *Client) replaceRef(ref *plumbing.Reference) (undo func(), err error) {
	store := c.gitRepo.Storer
	previous, err := store.Reference(ref.Name())
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, err
	}
	blocking, err := c.blockingRefs(ref.Name())
	if err != nil {
		return nil, err
	}
	undo = func() {
		if previous != nil {
			_ = store.SetReference(previous)
		} else {
			_ = store.RemoveReference(ref.Name())
		}
		for _, old := range blocking {
			c.removeEmptyRefDirs(old.Name())
			_ = store.SetReference(old)
		}
	}
	for _, old := range blocking {
		if err := store.RemoveReference(old.Name()); err != nil {
			undo()
			return nil, err
		}
	}
	c.removeEmptyRefDirs(ref.Name())
	if err := store.SetReference(ref); err != nil {
		// A failed ref write may already have truncated the previous ref.
		undo()
		return nil, err
	}
	return undo, nil
}

func (c *Client) blockingRefs(name plumbing.ReferenceName) ([]*plumbing.Reference, error) {
	dir := filepath.Join(c.path, ".git", "refs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	key := func(name plumbing.ReferenceName) string { return name.String() + "/" }
	if caseInsensitive(dir, entries) {
		key = func(name plumbing.ReferenceName) string { return strings.ToLower(name.String()) + "/" }
	}
	refs, err := c.gitRepo.Storer.IterReferences()
	if err != nil {
		return nil, err
	}
	wanted := key(name)
	var blocking []*plumbing.Reference
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		existing := key(ref.Name())
		if existing != wanted && (strings.HasPrefix(existing, wanted) || strings.HasPrefix(wanted, existing)) {
			blocking = append(blocking, ref)
		}
		return nil
	})
	return blocking, err
}

func (c *Client) removeEmptyRefDirs(name plumbing.ReferenceName) {
	removeEmptyDirs(filepath.Join(c.path, ".git", filepath.FromSlash(name.String())))
}

func removeEmptyDirs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			removeEmptyDirs(filepath.Join(dir, entry.Name()))
		}
	}
	_ = os.Remove(dir)
}

func (c *Client) validateTags(refs []*plumbing.Reference) error {
	dir := filepath.Join(c.path, ".git", "refs")
	entries, err := os.ReadDir(dir)
	if err != nil || !caseInsensitive(dir, entries) {
		return err
	}
	return c.checkTagCollisions(refs)
}

func (c *Client) checkTagCollisions(refs []*plumbing.Reference) error {
	tags, err := c.gitRepo.Tags()
	if err != nil {
		return err
	}
	local := make(map[string]string)
	err = tags.ForEach(func(tag *plumbing.Reference) error {
		name := tag.Name().Short()
		local[strings.ToLower(name)] = name
		return nil
	})
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if !ref.Name().IsTag() {
			continue
		}
		name := ref.Name().Short()
		if existing := local[strings.ToLower(name)]; existing != "" && existing != name {
			return fmt.Errorf("tag %q collides with existing local tag %q", name, existing)
		}
	}
	return nil
}

func (c *Client) fetchRemote() (*git.Remote, error) {
	remote, err := c.GetRemote()
	if err != nil {
		return nil, err
	}
	if urls := remote.Config().URLs; len(urls) == 0 || urls[0] == "" {
		return nil, fmt.Errorf("remote %q has no URL", c.remoteName)
	}
	return remote, nil
}

func (c *Client) advertisedRefs(ctx context.Context, auth transport.AuthMethod) ([]*plumbing.Reference, error) {
	remote, err := c.fetchRemote()
	if err != nil {
		return nil, err
	}
	return remote.ListContext(ctx, &git.ListOptions{Auth: auth})
}

func (c *Client) remoteDefaultVersion(ctx context.Context, auth transport.AuthMethod, dir string) (plumbing.ReferenceName, error) {
	refs, err := c.advertisedRefs(ctx, auth)
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return "", ErrNoVersion
	}
	if err != nil {
		return "", err
	}
	if err := c.validateTags(refs); err != nil {
		return "", err
	}
	var tags []*plumbing.Reference
	for _, ref := range refs {
		if ref.Name().IsTag() {
			tags = append(tags, ref)
		}
	}
	if len(tags) > 0 {
		if err := c.fetch(ctx, auth, false, allTags); err != nil {
			return "", err
		}
		// Cached tags can outlive their remote refs.
		name, err := c.latestFrom(storer.NewReferenceSliceIter(tags), plumbing.ZeroHash, dir)
		if !errors.Is(err, git.ErrTagNotFound) {
			return plumbing.NewTagReferenceName(name), err
		}
	}
	branch := advertisedBranch(refs)
	if branch == "" {
		return "", ErrNoVersion
	}
	return c.remoteRef(branch), c.fetchDefaultBranch(ctx, auth, branch)
}

// fetchTag fetches the first of refs that the remote has. Unless opts.QueryRemote is set, a local
// tag is used as it is, but does not win over an earlier one that only the remote has.
func (c *Client) fetchTag(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions, refs []plumbing.ReferenceName) (plumbing.ReferenceName, error) {
	// go-git expands even fully qualified fetch sources when the exact ref is missing.
	advertised, err := c.advertisedRefs(ctx, auth)
	if err != nil {
		return "", err
	}
	for _, ref := range refs {
		found, collision, err := c.localTag(ref)
		if err != nil || (found && !opts.QueryRemote) {
			return ref, err
		}
		if !slices.ContainsFunc(advertised, func(remote *plumbing.Reference) bool { return remote.Name() == ref }) {
			continue
		}
		if collision != "" {
			return "", fmt.Errorf("tag %q collides with existing local tag %q", ref.Short(), collision)
		}
		return ref, c.fetch(ctx, auth, opts.Debug, config.RefSpec("+"+ref.String()+":"+ref.String()))
	}
	return "", git.ErrTagNotFound
}

// Keep lookup refs and negotiation state ephemeral, but write complete packs to the real object store.
type lookupStorage struct {
	*memory.Storage
	writer storer.PackfileWriter
}

func (s lookupStorage) PackfileWriter() (io.WriteCloser, error) {
	return s.writer.PackfileWriter()
}

func (c *Client) fetchCommit(ctx context.Context, auth transport.AuthMethod, debug bool, hash plumbing.Hash) error {
	remote, err := c.fetchRemote()
	if err != nil {
		return err
	}
	writer, ok := c.gitRepo.Storer.(storer.PackfileWriter)
	if !ok {
		return errors.New("repository storage does not support packfile writes")
	}
	lookup := git.NewRemote(lookupStorage{memory.NewStorage(), writer}, remote.Config())
	err = fetchRefs(ctx, lookup, auth, debug, 1, config.RefSpec(hash.String()+":refs/teachart/lookup/commit"))
	if !shouldFetchHistory(ctx, err) {
		return err
	}
	const heads = "+refs/heads/*:refs/teachart/lookup/heads/*"
	const tags = "+refs/tags/*:refs/teachart/lookup/tags/*"
	return fetchRefs(ctx, lookup, auth, debug, 0, heads, tags)
}

func (c *Client) fetch(ctx context.Context, auth transport.AuthMethod, debug bool, specs ...config.RefSpec) error {
	remote, err := c.fetchRemote()
	if err != nil {
		return err
	}
	return fetchRefs(ctx, remote, auth, debug, 1, specs...)
}

func fetchRefs(ctx context.Context, remote *git.Remote, auth transport.AuthMethod, debug bool, depth int, specs ...config.RefSpec) error {
	opts := &git.FetchOptions{
		RemoteName: remote.Config().Name,
		Auth:       auth,
		Depth:      depth,
		Tags:       git.NoTags,
		RefSpecs:   specs,
		Force:      true,
	}
	if debug {
		opts.Progress = os.Stderr
	}
	err := remote.FetchContext(ctx, opts)
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	return err
}
