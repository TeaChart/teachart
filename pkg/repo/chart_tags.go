// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"path"
	"strings"

	"github.com/Masterminds/semver/v3"
)

func isFullVersion(version string) bool {
	_, err := semver.StrictNewVersion(strings.TrimPrefix(version, "v"))
	return err == nil
}

func chartTagPrefix(dir string) string {
	return path.Base(dir) + "-"
}

// ownVersion returns the version in a tag such as web-1.2.0 or web-v1.2.0 of the chart directory
// charts/web, keeping the v.
func ownVersion(dir, tag string) (string, bool) {
	version, ok := strings.CutPrefix(tag, chartTagPrefix(dir))
	return version, ok && isFullVersion(version)
}

// splitChartTags drops the tags that belong to neither the chart in dir nor the whole repository.
func splitChartTags(dir string, tags []TagCandidate) (own, shared []TagCandidate) {
	if dir == "" {
		return nil, tags
	}
	for _, tag := range tags {
		if version, ok := ownVersion(dir, tag.Name); ok {
			tag.Version = version
			own = append(own, tag)
		} else if ClassifyVersion(tag.Name) != KindOther {
			shared = append(shared, tag)
		}
	}
	return own, shared
}

// requestedTags returns the tags that a requested version may refer to, best match first.
func requestedTags(dir, version string) []string {
	if dir == "" || !isFullVersion(version) {
		return []string{version}
	}
	other, found := strings.CutPrefix(version, "v")
	if !found {
		other = "v" + version
	}
	prefix := chartTagPrefix(dir)
	return []string{prefix + version, prefix + other, version}
}

// ChartVersions lists the versions of the chart in dir, or of the root chart if dir is empty.
func (r *RemoteTags) ChartVersions(ctx context.Context, dir string) (*VersionList, error) {
	own, shared := splitChartTags(dir, r.Candidates())
	list, err := r.Versions(ctx, own)
	if err != nil || len(list.Versions) > 0 {
		return list, err
	}
	return r.Versions(ctx, shared)
}

// RequestedVersion returns the version of the tag that a requested version refers to. The tag may
// no longer exist.
func (r *RemoteTags) RequestedVersion(dir, version string) string {
	if dir == "" {
		return version
	}
	tag := version
	for _, name := range requestedTags(dir, version) {
		if _, ok := r.targets[name]; ok {
			tag = name
			break
		}
	}
	if own, ok := ownVersion(dir, tag); ok {
		return own
	}
	return tag
}

// CurrentChart is like Current for the tags of the chart in dir, preferring its own tags.
func (r *RemoteTags) CurrentChart(ctx context.Context, dir, commit string) (*TagCandidate, error) {
	own, shared := splitChartTags(dir, r.Candidates())
	current, err := r.Current(ctx, own, commit)
	if err != nil || current != nil {
		return current, err
	}
	return r.Current(ctx, shared, commit)
}
