// Copyright © 2026 TeaChart Authors

package repo

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func tagOnDay(name string, day int) TagCandidate {
	return TagCandidate{Name: name, Version: name, CommitTime: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}
}

func tagNames(tags []TagCandidate) []string {
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = tag.Name
	}
	return names
}

func TestClassifyVersion(t *testing.T) {
	for kind, names := range map[VersionKind][]string{
		KindStable: {
			"v2.0.0", "2.0.0", "v2", "1.4", "v1.4", "2024.01.05", "2025.01.03", "v2024.01.05",
			"1.0.0+build", "v1+build-1", "v20240105",
		},
		KindPrerelease: {"v1.0.0-rc.1", "1.4-beta", "v2-rc.1", "v1.0.0-rc.1+build", "2024.01.05-rc.1"},
		KindOther: {
			"", "v", "2", "20240105", "2024-01-05", "2024-01.05", "2+1.0", "nightly", "release-1.2.3",
			"mychart-1.2.3", "V1.2.3", "1.2.3.4", "v1.0.0-", "v1.0.0-rc..1",
			"v99999999999999999999.0.0", "1.99999999999999999999", "1.0.99999999999999999999",
		},
	} {
		for _, name := range names {
			require.Equal(t, kind, ClassifyVersion(name), name)
		}
	}
}

func TestSortTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		tags []TagCandidate
		want []string
	}{
		{
			"stable, prerelease, other",
			[]TagCandidate{tagOnDay("v2.0.0", 1), tagOnDay("v1.0.5", 2), tagOnDay("v2.1.0-rc.1", 3), tagOnDay("nightly", 4)},
			[]string{"v2.0.0", "v1.0.5", "v2.1.0-rc.1", "nightly"},
		},
		{
			"numeric segments",
			[]TagCandidate{tagOnDay("v1.10.0", 1), tagOnDay("v1.9.0", 2)},
			[]string{"v1.10.0", "v1.9.0"},
		},
		{
			"prereleases",
			[]TagCandidate{tagOnDay("v1.0.0-rc.10", 1), tagOnDay("v1.0.0-rc.2", 2), tagOnDay("v1.0.0-rc.1", 3)},
			[]string{"v1.0.0-rc.10", "v1.0.0-rc.2", "v1.0.0-rc.1"},
		},
		{
			"short versions and leading zeros",
			[]TagCandidate{
				tagOnDay("2025.01.03", 1), tagOnDay("2024.10.12", 2), tagOnDay("2024.01.05", 3),
				tagOnDay("v2", 4), tagOnDay("1.4", 5),
			},
			[]string{"2025.01.03", "2024.10.12", "2024.01.05", "v2", "1.4"},
		},
		{
			"names that are not versions",
			[]TagCandidate{
				tagOnDay("v0.0.1", 1), tagOnDay("20240105", 2), tagOnDay("2024-01-05", 3),
				tagOnDay("release-1.2.3", 4), tagOnDay("v99999999999999999999.0.0", 5),
			},
			[]string{"v0.0.1", "v99999999999999999999.0.0", "release-1.2.3", "2024-01-05", "20240105"},
		},
		{
			"prerelease before a later other tag",
			[]TagCandidate{tagOnDay("nightly", 2), tagOnDay("v1.0.0-rc.1", 1)},
			[]string{"v1.0.0-rc.1", "nightly"},
		},
		{
			"equal versions by time, then name",
			[]TagCandidate{tagOnDay("2.0.0", 1), tagOnDay("v2.0.0+build", 1), tagOnDay("v2", 2), tagOnDay("v2.0.0", 1)},
			[]string{"v2", "v2.0.0+build", "v2.0.0", "2.0.0"},
		},
		{
			"other tags by time, then name",
			[]TagCandidate{tagOnDay("stable-b", 1), tagOnDay("stable-a", 2), tagOnDay("stable-c", 1)},
			[]string{"stable-a", "stable-c", "stable-b"},
		},
		{"empty", nil, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				input := slices.Clone(tc.tags)
				require.Equal(t, tc.want, tagNames(SortTags(input)))
				require.Equal(t, tc.tags, input)
				slices.Reverse(tc.tags)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v2.1.0-rc.1", "v2.0.0", 1, true},
		{"v2.1.0-rc.1", "v2.1.0", -1, true},
		{"v1.10.0", "v1.9.0", 1, true},
		{"v2", "v2.0.0", 0, true},
		{"1.0.0+a", "1.0.0+b", 0, true},
		{"nightly", "v1.0.0", 0, false},
		{"nightly", "nightly", 0, false},
		{"20240105", "v1.0.0", 0, false},
	} {
		got, ok := CompareVersions(tc.a, tc.b)
		require.Equal(t, tc.ok, ok, "%s, %s", tc.a, tc.b)
		require.Equal(t, tc.want, got, "%s, %s", tc.a, tc.b)
		got, ok = CompareVersions(tc.b, tc.a)
		require.Equal(t, tc.ok, ok, "%s, %s", tc.b, tc.a)
		require.Equal(t, -tc.want, got, "%s, %s", tc.b, tc.a)
	}
	sorted := SortTags([]TagCandidate{tagOnDay("v2.1.0-rc.1", 2), tagOnDay("v2.0.0", 1)})
	require.Equal(t, []string{"v2.0.0", "v2.1.0-rc.1"}, tagNames(sorted))
}

func TestSortTagsWithVersionText(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
	sorted := SortTags([]TagCandidate{
		{Name: "web-2.0.0-rc.1", Version: "2.0.0-rc.1", CommitTime: day(2)},
		{Name: "web-1.9.0", Version: "1.9.0", CommitTime: day(3)},
		{Name: "web-1.10.0", Version: "1.10.0", CommitTime: day(1)},
	})
	require.Equal(t, []string{"web-1.10.0", "web-1.9.0", "web-2.0.0-rc.1"}, tagNames(sorted))
}
