// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/memory"
)

func (c *Client) remoteMain() plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(c.remoteName, "main")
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
	main := config.RefSpec("+refs/heads/main:" + c.remoteMain().String())
	const tags config.RefSpec = "+refs/tags/*:refs/tags/*"
	err = c.fetch(ctx, auth, false, main, tags)
	if errors.Is(err, git.NoMatchingRefSpecError{}) {
		err = c.fetch(ctx, auth, false, tags)
		if err == nil {
			_, err = c.GetLatestTag()
		}
	}
	if errors.Is(err, transport.ErrEmptyRemoteRepository) || errors.Is(err, git.ErrTagNotFound) {
		return ErrNoVersion
	}
	return err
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

func (c *Client) remoteLatestTag(ctx context.Context, auth transport.AuthMethod) (plumbing.ReferenceName, error) {
	refs, err := c.advertisedRefs(ctx, auth)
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
	if len(tags) == 0 {
		return "", git.ErrTagNotFound
	}
	if err := c.fetch(ctx, auth, false, "+refs/tags/*:refs/tags/*"); err != nil {
		return "", err
	}
	// Cached tags can outlive their remote refs.
	name, err := c.latestFrom(storer.NewReferenceSliceIter(tags), plumbing.ZeroHash)
	return plumbing.NewTagReferenceName(name), err
}

func (c *Client) fetchTag(ctx context.Context, auth transport.AuthMethod, debug bool, ref plumbing.ReferenceName) error {
	// go-git expands even fully qualified fetch sources when the exact ref is missing.
	refs, err := c.advertisedRefs(ctx, auth)
	if err != nil {
		return err
	}
	for _, advertised := range refs {
		if advertised.Name() == ref {
			return c.fetch(ctx, auth, debug, config.RefSpec("+"+ref.String()+":"+ref.String()))
		}
	}
	return git.ErrTagNotFound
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
