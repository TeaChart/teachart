// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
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
	if opts.Commit != "" {
		checkout.Hash, err = c.resolveCommit(ctx, auth, opts)
	} else {
		checkout.Branch, err = c.resolveVersion(ctx, auth, opts)
	}
	if err != nil {
		return err
	}
	if checkout.Branch.IsTag() {
		ref, err := c.gitRepo.Reference(checkout.Branch, true)
		if err != nil {
			return err
		}
		commit, err := c.tagCommit(ref.Hash())
		if err != nil {
			return err
		}
		if commit == nil {
			return fmt.Errorf("tag %q does not point to a commit", checkout.Branch.Short())
		}
		checkout.Branch = ""
		checkout.Hash = commit.Hash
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
	main, err := c.gitRepo.Reference(c.remoteMain(), true)
	if err != nil {
		return "", err
	}
	branch := plumbing.NewBranchReferenceName("main")
	return branch, c.gitRepo.Storer.SetReference(plumbing.NewHashReference(branch, main.Hash()))
}

var commitPattern = regexp.MustCompile(`^[a-fA-F0-9]{1,40}$`)

func (c *Client) resolveCommit(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions) (plumbing.Hash, error) {
	id := strings.ToLower(opts.Commit)
	if !commitPattern.MatchString(id) {
		return plumbing.ZeroHash, ErrInvalidCommit
	}
	if len(id) < 40 {
		return c.localCommit(id)
	}
	hash := plumbing.NewHash(id)
	_, err := c.gitRepo.CommitObject(hash)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		err = c.fetch(ctx, auth, opts.Debug, 1, config.RefSpec(id+":refs/teachart/commit"))
		if shouldFetchHistory(ctx, err) {
			err = c.lookupInMain(ctx, auth, opts.Debug, hash)
		} else if err == nil {
			_, err = c.gitRepo.CommitObject(hash)
		}
	}
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("cannot find commit %s: %w", id, err)
	}
	return hash, nil
}

func (c *Client) lookupInMain(ctx context.Context, auth transport.AuthMethod, debug bool, hash plumbing.Hash) error {
	const lookup = "refs/teachart/lookup/main"
	err := c.fetch(ctx, auth, debug, 0, "+refs/heads/main:"+lookup)
	if err == nil {
		_, err = c.gitRepo.CommitObject(hash)
	}
	cleanupErr := c.gitRepo.Storer.RemoveReference(lookup)
	if errors.Is(cleanupErr, plumbing.ErrReferenceNotFound) {
		return err
	}
	return errors.Join(err, cleanupErr)
}

func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) {
		return true
	}
	// x/crypto/ssh returns a plain error when the client exhausts its authentication methods.
	msg := err.Error()
	return strings.Contains(msg, "ssh: unable to authenticate") ||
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
