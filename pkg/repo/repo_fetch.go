// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage"
)

func (c *Client) remoteMain() plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(c.remoteName, "main")
}

func (c *Client) Sync(ctx context.Context, auth transport.AuthMethod) error {
	return c.syncRefs(ctx, auth, 1)
}

func (c *Client) syncRefs(ctx context.Context, auth transport.AuthMethod, depth int) error {
	refs, err := c.advertisedRefs(ctx, auth)
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return ErrNoVersion
	}
	if err != nil {
		return err
	}
	dir := filepath.Join(c.path, ".git", "refs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if caseInsensitive(dir, entries) {
		if err := c.checkTagCollisions(refs); err != nil {
			return err
		}
	}
	main := config.RefSpec("+refs/heads/main:" + c.remoteMain().String())
	const tags config.RefSpec = "+refs/tags/*:refs/tags/*"
	err = c.fetch(ctx, auth, false, depth, main, tags)
	if errors.Is(err, git.NoMatchingRefSpecError{}) {
		err = c.fetch(ctx, auth, false, depth, tags)
		if err == nil {
			_, err = c.GetLatestTag()
		}
	}
	if errors.Is(err, transport.ErrEmptyRemoteRepository) || errors.Is(err, git.ErrTagNotFound) {
		return ErrNoVersion
	}
	return err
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

func (c *Client) fetchTag(ctx context.Context, auth transport.AuthMethod, debug bool, ref plumbing.ReferenceName) error {
	// go-git expands even fully qualified fetch sources when the exact ref is missing.
	refs, err := c.advertisedRefs(ctx, auth)
	if err != nil {
		return err
	}
	for _, advertised := range refs {
		if advertised.Name() == ref {
			return c.fetch(ctx, auth, debug, 1, config.RefSpec("+"+ref.String()+":"+ref.String()))
		}
	}
	return git.ErrTagNotFound
}

type fullHistoryStorage struct{ storage.Storer }

// go-git otherwise advertises shallow tips as complete history during a depth-zero fetch.
func (fullHistoryStorage) IterReferences() (storer.ReferenceIter, error) {
	return storer.NewReferenceSliceIter(nil), nil
}

func (c *Client) fetch(ctx context.Context, auth transport.AuthMethod, debug bool, depth int, specs ...config.RefSpec) error {
	remote, err := c.fetchRemote()
	if err != nil {
		return err
	}
	if depth == 0 {
		remote = git.NewRemote(fullHistoryStorage{c.gitRepo.Storer}, remote.Config())
	}
	opts := &git.FetchOptions{
		RemoteName: c.remoteName,
		Auth:       auth,
		Depth:      depth,
		Tags:       git.NoTags,
		RefSpecs:   specs,
		Force:      true,
	}
	if debug {
		opts.Progress = os.Stdout
	}
	err = remote.FetchContext(ctx, opts)
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	return err
}
