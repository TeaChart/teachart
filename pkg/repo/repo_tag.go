// Copyright © 2024 TeaChart Authors

package repo

import (
	"errors"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

func (c *Client) GetLatestTag() (string, error) {
	if err := c.LoadGitRepo(); err != nil {
		return "", err
	}
	return c.latestTag(plumbing.ZeroHash, "")
}

func (c *Client) tagCommit(hash plumbing.Hash) (*object.Commit, error) {
	for {
		obj, err := c.gitRepo.Object(plumbing.AnyObject, hash)
		if err != nil {
			return nil, err
		}
		switch o := obj.(type) {
		case *object.Tag:
			hash = o.Target
		case *object.Commit:
			return o, nil
		default:
			return nil, nil
		}
	}
}

func (c *Client) latestTag(at plumbing.Hash, dir string) (string, error) {
	tags, err := c.gitRepo.Tags()
	if err != nil {
		return "", err
	}
	return c.latestFrom(tags, at, dir)
}

func (c *Client) latestFrom(tags storer.ReferenceIter, at plumbing.Hash, dir string) (string, error) {
	var candidates []TagCandidate
	err := tags.ForEach(func(ref *plumbing.Reference) error {
		commit, err := c.tagCommit(ref.Hash())
		if err != nil {
			return err
		}
		if commit == nil || (!at.IsZero() && at != commit.Hash) {
			return nil
		}
		name := strings.TrimPrefix(ref.Name().String(), "refs/tags/")
		candidates = append(candidates, TagCandidate{Name: name, Version: name, CommitTime: commit.Committer.When})
		return nil
	})
	if err != nil {
		return "", err
	}
	own, shared := splitChartTags(dir, candidates)
	candidates = own
	if len(own) == 0 {
		candidates = shared
	}
	if len(candidates) == 0 {
		return "", git.ErrTagNotFound
	}
	return SortTags(candidates)[0].Name, nil
}

func (c *Client) CurrentVersion() (string, error) {
	if err := c.LoadGitRepo(); err != nil {
		return "", err
	}
	head, err := c.gitRepo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "-", nil
	}
	if err != nil {
		return "", err
	}
	name, err := c.latestTag(head.Hash(), "")
	if !errors.Is(err, git.ErrTagNotFound) {
		return name, err
	}
	if head.Name().IsBranch() {
		return head.Name().Short(), nil
	}
	return head.Hash().String()[:7], nil
}
