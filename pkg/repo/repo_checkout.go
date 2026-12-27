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
	// Dir selects the tags of the chart in this directory, which must exist in the selected version.
	Dir string
	// QueryRemote resolves the version on the remote even when it is available locally.
	QueryRemote bool
}

func (c *Client) Checkout(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions) error {
	if err := c.LoadGitRepo(); err != nil {
		return err
	}
	worktree, err := c.gitRepo.Worktree()
	if err != nil {
		return err
	}
	var branch plumbing.ReferenceName
	var hash plumbing.Hash
	var selected string
	if opts.Commit != "" {
		hash, err = c.resolveCommit(opts.Commit)
		if err != nil {
			return err
		}
		selected = "commit " + hash.String()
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
		if short, ok := strings.CutPrefix(name.String(), c.remoteRef("").String()); ok {
			branch = plumbing.NewBranchReferenceName(short)
			selected = "branch " + short
		} else {
			commit, err := c.tagCommit(hash)
			if err != nil {
				return err
			}
			if commit == nil {
				return fmt.Errorf("tag %q does not point to a commit", name.Short())
			}
			hash = commit.Hash
			selected = "version " + strings.TrimPrefix(name.String(), "refs/tags/")
		}
	}
	if err := c.ensureCommit(ctx, auth, opts.Debug, hash); err != nil {
		return fmt.Errorf("cannot find commit %s: %w", hash, err)
	}
	if err := c.applyCheckout(worktree, branch, hash); err != nil || opts.Dir == "" {
		return err
	}
	if err := checkChartDir(c.path, opts.Dir); err != nil {
		return fmt.Errorf("%s: %w", selected, err)
	}
	return nil
}

func (c *Client) HeadCommit() (string, error) {
	if err := c.LoadGitRepo(); err != nil {
		return "", err
	}
	head, err := c.gitRepo.Head()
	if err != nil {
		return "", err
	}
	return head.Hash().String(), nil
}

func (c *Client) applyCheckout(worktree *git.Worktree, target plumbing.ReferenceName, hash plumbing.Hash) error {
	store := c.gitRepo.Storer
	head, err := store.Reference(plumbing.HEAD)
	if err != nil {
		return err
	}
	previous, err := c.gitRepo.Head()
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	undoBranch := func() {}
	checkout := &git.CheckoutOptions{Branch: target, Force: true}
	if target == "" {
		checkout.Hash = hash
	} else {
		undoBranch, err = c.replaceRef(plumbing.NewHashReference(target, hash))
		if err != nil {
			return err
		}
	}
	if err := worktree.Checkout(checkout); err != nil {
		if previous != nil {
			_ = worktree.Checkout(&git.CheckoutOptions{Hash: previous.Hash(), Force: true})
		}
		undoBranch()
		_ = store.SetReference(head)
		return err
	}
	return nil
}

func (c *Client) resolveVersion(ctx context.Context, auth transport.AuthMethod, opts CheckOutOptions) (plumbing.ReferenceName, error) {
	if opts.Version == "" || opts.Version == "latest" {
		if opts.QueryRemote {
			return c.remoteDefaultVersion(ctx, auth, opts.Dir)
		}
		ref, err := c.defaultVersion(opts.Dir)
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			if err := c.Sync(ctx, auth); err != nil {
				return "", err
			}
			ref, err = c.defaultVersion(opts.Dir)
			if opts.Dir != "" && errors.Is(err, plumbing.ErrReferenceNotFound) {
				err = ErrNoVersion
			}
		}
		return ref, err
	}
	var refs []plumbing.ReferenceName
	for _, name := range requestedTags(opts.Dir, opts.Version) {
		ref := plumbing.NewTagReferenceName(name)
		if err := ref.Validate(); err != nil {
			return "", fmt.Errorf("invalid tag %q: %w", name, err)
		}
		refs = append(refs, ref)
	}
	found, collision, err := c.localTag(refs[0])
	if err != nil || (found && !opts.QueryRemote) {
		return refs[0], err
	}
	if collision != "" {
		return "", fmt.Errorf("tag %q collides with existing local tag %q", refs[0].Short(), collision)
	}
	ref, err := c.fetchTag(ctx, auth, opts, refs)
	if err != nil && opts.Dir != "" {
		return "", fmt.Errorf("find version %q of %s: %w", opts.Version, opts.Dir, err)
	}
	if err != nil {
		return "", fmt.Errorf("fetch tag %q: %w", opts.Version, err)
	}
	return ref, nil
}

// localTag also returns a different tag whose name differs from ref only in case.
func (c *Client) localTag(ref plumbing.ReferenceName) (found bool, collision string, err error) {
	// Loose ref paths can match a different tag on case-insensitive filesystems.
	tags, err := c.gitRepo.Tags()
	if err != nil {
		return false, "", err
	}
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
	return found, collision, err
}

func (c *Client) defaultVersion(dir string) (plumbing.ReferenceName, error) {
	tag, err := c.latestTag(plumbing.ZeroHash, dir)
	if !errors.Is(err, git.ErrTagNotFound) {
		return plumbing.NewTagReferenceName(tag), err
	}
	branch, err := c.recordedBranch()
	if err != nil {
		return "", err
	}
	_, err = c.gitRepo.Reference(branch, true)
	return branch, err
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

var rejectedWant = regexp.MustCompile(`(?i)\bwant\s+[a-f0-9]+\s+not valid\b`)

func shouldFetchHistory(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		isAuthError(err) || errors.Is(err, transport.ErrRepositoryNotFound) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return errors.Is(err, git.ErrExactSHA1NotSupported) || strings.Contains(msg, "not our ref") ||
		rejectedWant.MatchString(msg) || strings.Contains(msg, "server does not allow request for unadvertised object")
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
