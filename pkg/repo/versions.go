// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/yp05327/teachart/pkg/app"
)

// RemoteTags holds the tags a remote advertised, without using any local repository.
type RemoteTags struct {
	url  string
	auth transport.AuthMethod
	// targets maps tag names to fully peeled hashes, which may not be commits.
	targets map[string]plumbing.Hash
}

type VersionList struct {
	// Versions is ordered newest first. CommitTime is set only where the order depended on it.
	Versions []TagCandidate
	// Latest is the tag the default rule selects, nil when there is none.
	Latest *TagCandidate
}

// ListRemoteTags returns an empty result for a remote without tags. auth is sent only to the host of url.
func ListRemoteTags(ctx context.Context, url string, auth transport.AuthMethod) (*RemoteTags, error) {
	if _, err := transport.NewEndpoint(url); err != nil || url == "" {
		// The parse error would repeat the URL with its credentials.
		return nil, errors.New("invalid Git repository URL")
	}
	r := &RemoteTags{url: url, auth: auth, targets: make(map[string]plumbing.Hash)}
	refs, err := runWithContext(ctx, func() ([]*plumbing.Reference, error) {
		return r.remote(nil).ListContext(ctx, &git.ListOptions{Auth: auth, PeelingOption: git.AppendPeeled})
	})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list remote Git tags: %w", publicError(err))
	}
	for _, ref := range refs {
		if !ref.Name().IsTag() {
			continue
		}
		name, peeled := strings.CutSuffix(strings.TrimPrefix(ref.Name().String(), "refs/tags/"), "^{}")
		if _, ok := r.targets[name]; !ok || peeled {
			r.targets[name] = ref.Hash()
		}
	}
	return r, nil
}

func (r *RemoteTags) remote(repo *git.Repository) *git.Remote {
	remoteConfig := &config.RemoteConfig{Name: app.DefaultRemoteName, URLs: []string{r.url}}
	if repo == nil {
		return git.NewRemote(nil, remoteConfig)
	}
	return git.NewRemote(repo.Storer, remoteConfig)
}

// Candidates returns every remote tag without its commit time.
func (r *RemoteTags) Candidates() []TagCandidate {
	candidates := make([]TagCandidate, 0, len(r.targets))
	for _, name := range slices.Sorted(maps.Keys(r.targets)) {
		candidates = append(candidates, TagCandidate{Name: name, Version: name})
	}
	return candidates
}

// Versions ignores candidates whose Name is not a remote tag. Only tags that decide Latest or the
// order are fetched, so a lower tag that does not point to a commit can still be listed.
func (r *RemoteTags) Versions(ctx context.Context, candidates []TagCandidate) (*VersionList, error) {
	tags := slices.DeleteFunc(slices.Clone(candidates), func(tag TagCandidate) bool {
		_, ok := r.targets[tag.Name]
		return !ok
	})
	commits := make(map[string]*object.Commit)
	for {
		tags = SortTags(tags)
		listed := tags
		if i := slices.IndexFunc(tags, func(tag TagCandidate) bool {
			return ClassifyVersion(tag.Version) == KindOther
		}); i > 0 {
			listed = tags[:i]
		}
		var pending []string
		for i, tag := range listed {
			if _, ok := commits[tag.Name]; !ok && needsCommit(listed, i) {
				pending = append(pending, tag.Name)
			}
		}
		if len(pending) == 0 {
			return newVersionList(listed), nil
		}
		fetched, err := r.fetchCommits(ctx, pending)
		if err != nil {
			return nil, fmt.Errorf("fetch remote Git tags: %w", publicError(err))
		}
		maps.Copy(commits, fetched)
		tags = slices.DeleteFunc(tags, func(tag TagCandidate) bool {
			commit, ok := commits[tag.Name]
			return ok && commit == nil
		})
		for i := range tags {
			if commit := commits[tags[i].Name]; commit != nil {
				tags[i].CommitTime = commit.Committer.When
			}
		}
	}
}

// needsCommit expects tags in SortTags order, where equal versions are adjacent.
func needsCommit(tags []TagCandidate, i int) bool {
	kind := ClassifyVersion(tags[i].Version)
	if kind == KindOther || i == 0 || ClassifyVersion(tags[i-1].Version) != kind {
		return true
	}
	equal := func(a, b TagCandidate) bool {
		order, ok := CompareVersions(a.Version, b.Version)
		return ok && order == 0
	}
	return equal(tags[i-1], tags[i]) || i+1 < len(tags) && equal(tags[i], tags[i+1])
}

func newVersionList(sorted []TagCandidate) *VersionList {
	if len(sorted) == 0 {
		return &VersionList{}
	}
	latest := sorted[0]
	versions := slices.Clone(sorted)
	// A stable sort keeps the SortTags order of equal versions and of tags without a version.
	slices.SortStableFunc(versions, func(a, b TagCandidate) int {
		order, _ := CompareVersions(b.Version, a.Version)
		return order
	})
	return &VersionList{Versions: versions, Latest: &latest}
}

// Current returns nil when no candidate points at commit, which must be a full hash.
func (r *RemoteTags) Current(ctx context.Context, candidates []TagCandidate, commit string) (*TagCandidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hash := plumbing.NewHash(commit)
	if hash.IsZero() {
		return nil, nil
	}
	var matches []TagCandidate
	for _, tag := range candidates {
		if r.targets[tag.Name] == hash {
			matches = append(matches, tag)
		}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	return &SortTags(matches)[0], nil
}

// fetchCommits maps a tag that does not point to a commit to nil.
func (r *RemoteTags) fetchCommits(ctx context.Context, names []string) (map[string]*object.Commit, error) {
	dir, err := os.MkdirTemp("", "teachart-versions-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return runWithContext(ctx, func() (map[string]*object.Commit, error) {
		// Also remove what an abandoned fetch writes after the caller has returned.
		defer func() { _ = os.RemoveAll(dir) }()
		repo, err := git.PlainInit(dir, true)
		if err != nil {
			return nil, err
		}
		// Numbered refs avoid collisions between tag names on case-insensitive file systems.
		localRef := func(i int) plumbing.ReferenceName {
			return plumbing.ReferenceName(fmt.Sprintf("refs/teachart/versions/%d", i))
		}
		specs := make([]config.RefSpec, len(names))
		for i, name := range names {
			specs[i] = config.RefSpec(fmt.Sprintf("+%s:%s", plumbing.NewTagReferenceName(name), localRef(i)))
		}
		if err := fetchRefs(ctx, r.remote(repo), r.auth, false, 1, specs...); err != nil {
			return nil, err
		}
		client := &Client{gitRepo: repo}
		commits := make(map[string]*object.Commit, len(names))
		for i, name := range names {
			ref, err := repo.Storer.Reference(localRef(i))
			if err != nil {
				return nil, err
			}
			if commits[name], err = client.tagCommit(ref.Hash()); err != nil {
				return nil, err
			}
		}
		return commits, nil
	})
}

// runWithContext returns soon after ctx ends even if fn does not, because go-git connects to SSH
// and git:// remotes without a context.
func runWithContext[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		// go-git drops the context error from some of its errors.
		if r.err != nil && ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return r.value, r.err
	case <-ctx.Done():
		// Give fn a moment to close its files, so that they can be removed on Windows.
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		return zero, ctx.Err()
	}
}

var urlUserInfo = regexp.MustCompile(`(://)[^\s"]*@`)

// redactedError hides its cause from errors.As and errors.Unwrap, since the cause holds the credentials.
type redactedError struct {
	cause error
}

func (e redactedError) Error() string {
	return urlUserInfo.ReplaceAllString(e.cause.Error(), "$1")
}

func (e redactedError) Is(target error) bool {
	return errors.Is(e.cause, target)
}

func publicError(err error) error {
	// go-git appends the server's response body to these errors.
	for _, cause := range []error{transport.ErrAuthenticationRequired, transport.ErrAuthorizationFailed, transport.ErrRepositoryNotFound} {
		if errors.Is(err, cause) {
			return cause
		}
	}
	if isAuthError(err) {
		return transport.ErrAuthenticationRequired
	}
	return redactedError{err}
}
