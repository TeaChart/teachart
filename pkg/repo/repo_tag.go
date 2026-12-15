// Copyright © 2024 TeaChart Authors

package repo

import (
	"errors"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func (c *Client) GetLatestTag() (string, error) {
	if err := c.LoadGitRepo(); err != nil {
		return "", err
	}
	return c.latestTag(plumbing.ZeroHash)
}

func (c *Client) latestTag(at plumbing.Hash) (string, error) {
	tags, err := c.gitRepo.Tags()
	if err != nil {
		return "", err
	}
	var latest string
	var when time.Time
	err = tags.ForEach(func(ref *plumbing.Reference) error {
		hash := ref.Hash()
		tag, err := c.gitRepo.TagObject(hash)
		if err == nil {
			hash = tag.Target
		} else if !errors.Is(err, plumbing.ErrObjectNotFound) {
			return err
		}
		if !at.IsZero() && at != hash {
			return nil
		}
		commit, err := c.gitRepo.CommitObject(hash)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(ref.Name().String(), "refs/tags/")
		date := commit.Committer.When
		if latest == "" || date.After(when) || (date.Equal(when) && name > latest) {
			latest, when = name, date
		}
		return nil
	})
	if err == nil && latest == "" {
		return "", git.ErrTagNotFound
	}
	return latest, err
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
	name, err := c.latestTag(head.Hash())
	if !errors.Is(err, git.ErrTagNotFound) {
		return name, err
	}
	if head.Name().IsBranch() {
		return head.Name().Short(), nil
	}
	return head.Hash().String()[:7], nil
}
