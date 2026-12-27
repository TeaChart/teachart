// Copyright © 2026 TeaChart Authors

package repo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/require"
)

const webDir = "charts/web"

func newChartsRemote(t *testing.T, tags ...string) tagRemote {
	t.Helper()
	r := newTagRemote(t)
	writeFile(t, filepath.Join(r.Path(), webDir, "Chart.yaml"), "name: frontend\nversion: 0.0.1\n")
	w, err := r.gitRepo.Worktree()
	require.NoError(t, err)
	_, err = w.Add(webDir)
	require.NoError(t, err)
	for i, tag := range tags {
		r.tag(tag, r.commit(i+1))
	}
	r.commit(len(tags) + 1)
	return r
}

func (r tagRemote) added() *Client {
	r.t.Helper()
	c := NewClient(r.t.TempDir(), NewClientOptions{})
	require.NoError(r.t, c.Init(r.Path()))
	require.NoError(r.t, c.Sync(r.t.Context(), nil))
	return c
}

// requireSelected takes an empty tag for the default branch.
func (r tagRemote) requireSelected(c *Client, tag string, opts CheckOutOptions) {
	r.t.Helper()
	name := plumbing.HEAD
	if tag != "" {
		name = plumbing.NewTagReferenceName(tag)
	}
	want, err := r.gitRepo.Reference(name, true)
	require.NoError(r.t, err)
	opts.Dir = webDir
	require.NoError(r.t, c.Checkout(r.t.Context(), nil, opts))
	head, err := c.HeadCommit()
	require.NoError(r.t, err)
	require.Equal(r.t, want.Hash().String(), head, "version %q", opts.Version)
}

func TestChartTags(t *testing.T) {
	for name, tc := range map[string]struct {
		tags []string
		want string
		// versions is what the version query lists, newest first.
		versions []string
	}{
		"own":                   {[]string{"web-1.10.0", "web-1.9.0", "db-2.0.0", "v3.0.0"}, "web-1.10.0", []string{"1.10.0", "1.9.0"}},
		"own with v":            {[]string{"web-v1.2.0", "web-1.1.0"}, "web-v1.2.0", []string{"v1.2.0", "1.1.0"}},
		"shared":                {[]string{"v1.2.0", "v1.1.0", "db-9.0.0", "nightly"}, "v1.2.0", []string{"v1.2.0", "v1.1.0"}},
		"none":                  {nil, "", nil},
		"only others":           {[]string{"db-2.0.0", "nightly"}, "", nil},
		"prerelease":            {[]string{"web-1.0.0", "web-1.1.0-rc.1"}, "web-1.0.0", []string{"1.1.0-rc.1", "1.0.0"}},
		"own prerelease only":   {[]string{"web-1.0.0-rc.1", "v2.0.0"}, "web-1.0.0-rc.1", []string{"1.0.0-rc.1"}},
		"build metadata":        {[]string{"web-1.0.0+build.1", "db-2.0.0"}, "web-1.0.0+build.1", []string{"1.0.0+build.1"}},
		"similar names":         {[]string{"web-api-1.0.0", "web-2-1.0.0", "myweb-1.0.0"}, "", nil},
		"dirs like versions":    {[]string{"v1-1.0.0", "v2-3.4.5", "v2-api-1.0.0"}, "", nil},
		"shared prerelease":     {[]string{"v1.2.0-rc.1", "v2-3.4.5"}, "v1.2.0-rc.1", []string{"v1.2.0-rc.1"}},
		"shared short version":  {[]string{"v1", "v1.1-rc.1", "v2-3.4.5"}, "v1", []string{"v1.1-rc.1", "v1"}},
		"similar and own":       {[]string{"web-0.1.0", "web-api-9.0.0", "web-2-8.0.0"}, "web-0.1.0", []string{"0.1.0"}},
		"incomplete version":    {[]string{"web-1.0", "web-1", "web-latest"}, "", nil},
		"chart name is not dir": {[]string{"web-1.0.0", "frontend-2.0.0"}, "web-1.0.0", []string{"1.0.0"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newChartsRemote(t, tc.tags...)
			c := r.added()
			for _, version := range []string{"", "latest"} {
				r.requireSelected(c, tc.want, CheckOutOptions{Version: version})
				r.requireSelected(c, tc.want, CheckOutOptions{Version: version, QueryRemote: true})
			}
			list, err := r.list().ChartVersions(t.Context(), webDir)
			require.NoError(t, err)
			var versions []string
			for _, tag := range list.Versions {
				versions = append(versions, tag.Version)
				r.requireSelected(c, tag.Name, CheckOutOptions{Version: tag.Version})
			}
			require.Equal(t, tc.versions, versions)
			if tc.want == "" {
				require.Nil(t, list.Latest)
			} else {
				require.Equal(t, tc.want, list.Latest.Name)
			}
		})
	}

	t.Run("requested", func(t *testing.T) {
		r := newChartsRemote(t, "1.2.0", "web-1.2.0", "web-v1.3.0", "web-1.4.0", "web-v1.4.0", "2.0.0", "db-3.0.0")
		c := r.added()
		tags := r.list()
		for version, want := range map[string][2]string{
			"1.2.0":      {"web-1.2.0", "1.2.0"},
			"v1.2.0":     {"web-1.2.0", "1.2.0"},
			"web-1.2.0":  {"web-1.2.0", "1.2.0"},
			"1.3.0":      {"web-v1.3.0", "v1.3.0"},
			"v1.3.0":     {"web-v1.3.0", "v1.3.0"},
			"web-v1.3.0": {"web-v1.3.0", "v1.3.0"},
			"1.4.0":      {"web-1.4.0", "1.4.0"},
			"v1.4.0":     {"web-v1.4.0", "v1.4.0"},
			"2.0.0":      {"2.0.0", "2.0.0"},
			"db-3.0.0":   {"db-3.0.0", "db-3.0.0"},
		} {
			r.requireSelected(c, want[0], CheckOutOptions{Version: version})
			r.requireSelected(c, want[0], CheckOutOptions{Version: version, QueryRemote: true})
			require.Equal(t, want[1], tags.RequestedVersion(webDir, version))
		}
		for _, version := range []string{"9.9.9", "3.0.0", "v2.0.0", "nightly"} {
			err := c.Checkout(t.Context(), nil, CheckOutOptions{Version: version, Dir: webDir})
			require.ErrorIs(t, err, git.ErrTagNotFound)
			require.ErrorContains(t, err, version)
		}
	})

	t.Run("own tag only on the remote", func(t *testing.T) {
		r := newChartsRemote(t, "1.0.0", "web-v1.1.0", "web-1.2.0")
		c := r.added()
		r.requireSelected(c, "1.0.0", CheckOutOptions{Version: "1.0.0"})
		r.tag("web-1.0.0", r.commit(10))
		r.tag("web-1.1.0", r.commit(11))
		r.requireSelected(c, "web-1.0.0", CheckOutOptions{Version: "1.0.0"})
		r.requireSelected(c, "web-1.1.0", CheckOutOptions{Version: "1.1.0"})

		require.NoError(t, os.Rename(filepath.Join(r.Path(), ".git"), filepath.Join(r.Path(), "moved")))
		require.NoError(t, c.Checkout(t.Context(), nil, CheckOutOptions{Version: "1.2.0", Dir: webDir}))
	})

	t.Run("missing directory", func(t *testing.T) {
		r := newTagRemote(t)
		before := r.commit(1)
		r.tag("web-1.0.0", before)
		writeFile(t, filepath.Join(r.Path(), webDir, "Chart.yaml"), "name: web")
		w, err := r.gitRepo.Worktree()
		require.NoError(t, err)
		_, err = w.Add(webDir)
		require.NoError(t, err)
		r.tag("web-0.9.0", r.commit(2))
		c := r.added()
		r.requireSelected(c, "web-0.9.0", CheckOutOptions{Version: "0.9.0"})
		for want, opts := range map[string]CheckOutOptions{
			"version web-1.0.0":         {},
			"web-1.0.0":                 {Version: "1.0.0"},
			"commit " + before.String(): {Commit: before.String()},
		} {
			opts.Dir = webDir
			err := c.Checkout(t.Context(), nil, opts)
			require.ErrorIs(t, err, ErrChartDirNotFound)
			require.ErrorContains(t, err, want)
			require.ErrorContains(t, err, webDir)
			head, err := c.HeadCommit()
			require.NoError(t, err)
			require.Equal(t, before.String(), head)
		}
	})
}
