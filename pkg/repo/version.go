// Copyright © 2026 TeaChart Authors

package repo

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
)

type VersionKind int

const (
	KindOther VersionKind = iota
	KindPrerelease
	KindStable
)

// TagCandidate is ranked by Version, which may be Name without a chart prefix.
type TagCandidate struct {
	Name       string
	Version    string
	CommitTime time.Time
}

func parseVersion(name string) (*semver.Version, VersionKind) {
	if !strings.HasPrefix(name, "v") {
		core := name
		if i := strings.IndexAny(name, "-+"); i >= 0 {
			core = name[:i]
		}
		// A bare number is more likely a date such as 20240105 than a major version.
		if !strings.Contains(core, ".") {
			return nil, KindOther
		}
	}
	version, err := semver.NewVersion(name)
	if err != nil {
		return nil, KindOther
	}
	if version.Prerelease() != "" {
		return version, KindPrerelease
	}
	return version, KindStable
}

func ClassifyVersion(name string) VersionKind {
	_, kind := parseVersion(name)
	return kind
}

// CompareVersions compares by semantic version precedence, without preferring stable versions.
// ok is false when either name is not a version.
func CompareVersions(a, b string) (result int, ok bool) {
	left, _ := parseVersion(a)
	right, _ := parseVersion(b)
	if left == nil || right == nil {
		return 0, false
	}
	return left.Compare(right), true
}

// SortTags returns a new slice with the default version first. Stable versions precede all
// prereleases, so use CompareVersions to tell which of two versions is higher.
func SortTags(tags []TagCandidate) []TagCandidate {
	type parsedTag struct {
		TagCandidate
		version *semver.Version
		kind    VersionKind
	}
	parsed := make([]parsedTag, len(tags))
	for i, tag := range tags {
		version, kind := parseVersion(tag.Version)
		parsed[i] = parsedTag{tag, version, kind}
	}
	slices.SortFunc(parsed, func(a, b parsedTag) int {
		if a.kind != b.kind {
			return cmp.Compare(b.kind, a.kind)
		}
		if a.kind != KindOther {
			if order := b.version.Compare(a.version); order != 0 {
				return order
			}
		}
		return cmp.Or(b.CommitTime.Compare(a.CommitTime), cmp.Compare(b.Name, a.Name))
	})
	sorted := make([]TagCandidate, len(parsed))
	for i, tag := range parsed {
		sorted[i] = tag.TagCandidate
	}
	return sorted
}
