// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

func (c *Client) remoteMain() plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(c.remoteName, "main")
}

func (c *Client) Sync(ctx context.Context, auth transport.AuthMethod) error {
	main := config.RefSpec("+refs/heads/main:" + c.remoteMain().String())
	const tags config.RefSpec = "+refs/tags/*:refs/tags/*"
	err := c.fetch(ctx, auth, false, main, tags)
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

func (c *Client) fetch(ctx context.Context, auth transport.AuthMethod, debug bool, specs ...config.RefSpec) error {
	remote, err := c.GetRemote()
	if err != nil {
		return err
	}
	if urls := remote.Config().URLs; len(urls) == 0 || urls[0] == "" {
		return fmt.Errorf("remote %q has no URL", c.remoteName)
	}
	opts := &git.FetchOptions{
		RemoteName: c.remoteName,
		Auth:       auth,
		Depth:      1,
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
