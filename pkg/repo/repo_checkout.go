// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

type CheckOutOptions struct {
	Version string
	Commit  string
	Debug   bool
}

func (c *Client) Checkout(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions) error {
	if err := c.LoadGitRepo(); err != nil {
		return err
	}
	worktree, err := c.gitRepo.Worktree()
	if err != nil {
		return err
	}
	checkout := &git.CheckoutOptions{Force: true}
	var hash plumbing.Hash
	if opts.Commit != "" {
		hash, err = c.resolveCommit(opts.Commit)
		if err != nil {
			return err
		}
	} else {
		name, err := c.resolveVersion(ctx, auth, opts)
		if err != nil {
			return err
		}
		ref, err := c.gitRepo.Reference(name, true)
		if err != nil {
			return err
		}
		hash = ref.Hash()
		if name == c.remoteMain() {
			checkout.Branch = plumbing.NewBranchReferenceName("main")
		} else {
			commit, err := c.tagCommit(hash)
			if err != nil {
				return err
			}
			if commit == nil {
				return fmt.Errorf("tag %q does not point to a commit", name.Short())
			}
			hash = commit.Hash
		}
	}
	if err := c.ensureCommit(ctx, auth, opts.Debug, hash); err != nil {
		return fmt.Errorf("cannot find commit %s: %w", hash, err)
	}
	if checkout.Branch == "" {
		checkout.Hash = hash
	} else if err := c.gitRepo.Storer.SetReference(plumbing.NewHashReference(checkout.Branch, hash)); err != nil {
		return err
	}
	return worktree.Checkout(checkout)
}

func (c *Client) resolveVersion(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions) (plumbing.ReferenceName, error) {
	if opts.Version == "" || opts.Version == "latest" {
		ref, err := c.defaultVersion()
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			if err := c.Sync(ctx, auth); err != nil {
				return "", err
			}
			return c.defaultVersion()
		}
		return ref, err
	}
	ref := plumbing.NewTagReferenceName(opts.Version)
	if err := ref.Validate(); err != nil {
		return "", fmt.Errorf("invalid tag %q: %w", opts.Version, err)
	}
	// Loose ref paths can match a different tag on case-insensitive filesystems.
	tags, err := c.gitRepo.Tags()
	if err != nil {
		return "", err
	}
	found := false
	var collision string
	err = tags.ForEach(func(tag *plumbing.Reference) error {
		if tag.Name() == ref {
			found = true
			return storer.ErrStop
		}
		if strings.EqualFold(tag.Name().String(), ref.String()) {
			collision = tag.Name().Short()
		}
		return nil
	})
	if err != nil || found {
		return ref, err
	}
	if collision != "" {
		return "", fmt.Errorf("tag %q collides with existing local tag %q", opts.Version, collision)
	}
	if err := c.fetchTag(ctx, auth, opts.Debug, ref); err != nil {
		return "", fmt.Errorf("fetch tag %q: %w", opts.Version, err)
	}
	return ref, nil
}

func (c *Client) defaultVersion() (plumbing.ReferenceName, error) {
	tag, err := c.GetLatestTag()
	if !errors.Is(err, git.ErrTagNotFound) {
		return plumbing.NewTagReferenceName(tag), err
	}
	main := c.remoteMain()
	_, err = c.gitRepo.Reference(main, true)
	return main, err
}

var commitPattern = regexp.MustCompile(`^[a-fA-F0-9]{1,40}$`)

func (c *Client) resolveCommit(id string) (plumbing.Hash, error) {
	if !commitPattern.MatchString(id) {
		return plumbing.ZeroHash, ErrInvalidCommit
	}
	if len(id) < 40 {
		return c.localCommit(strings.ToLower(id))
	}
	return plumbing.NewHash(id), nil
}

func (c *Client) ensureCommit(ctx context.Context, auth transport.AuthMethod, debug bool, hash plumbing.Hash) error {
	if err := c.checkCommit(hash); err == nil {
		return nil
	}
	if err := c.fetchCommit(ctx, auth, debug, hash); err != nil {
		return err
	}
	return c.checkCommit(hash)
}

func (c *Client) checkCommit(hash plumbing.Hash) error {
	commit, err := c.gitRepo.CommitObject(hash)
	if err != nil {
		return err
	}
	_, err = commit.Tree()
	return err
}

func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) {
		return true
	}
	// x/crypto/ssh returns a plain error when the client exhausts its authentication methods.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "too many authentication failures") ||
		strings.Contains(msg, "ssh: unable to authenticate") ||
		(strings.Contains(msg, "ssh: handshake failed") && strings.Contains(msg, "unable to authenticate"))
}

func shouldFetchHistory(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
		!isAuthError(err) && !errors.Is(err, transport.ErrRepositoryNotFound)
}

func (c *Client) localCommit(prefix string) (plumbing.Hash, error) {
	objects, err := c.gitRepo.Storer.IterEncodedObjects(plumbing.CommitObject)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	var match plumbing.Hash
	err = objects.ForEach(func(obj plumbing.EncodedObject) error {
		hash := obj.Hash()
		if strings.HasPrefix(hash.String(), prefix) {
			if !match.IsZero() && match != hash {
				return ErrInvalidCommit
			}
			match = hash
		}
		return nil
	})
	if err == nil && match.IsZero() {
		err = ErrInvalidCommit
	}
	return match, err
}
