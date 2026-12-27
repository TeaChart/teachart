// Copyright © 2026 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/internal/query"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

// versionQueryTimeout is a variable only for tests.
var versionQueryTimeout = 30 * time.Second

const noVersionTags = "the source has no version tags"

type chartVersion struct {
	version    string
	prerelease bool
}

type chartVersions struct {
	kind helmchart.SourceKind
	// list is ordered newest first and includes pre-releases.
	list []chartVersion
	// latest is the version selected by default, empty if there is none.
	latest string
	// tags is set only for Git sources.
	tags *repo.RemoteTags
	// dir is the directory of the chart in its Git repository, empty for the root.
	dir string
}

func newShowVersionsCmd(ctx context.Context, global *options.GlobalOptions, show *cobra.Command, chart *options.ChartOptions) *cobra.Command {
	var devel bool
	rejected := []string{"version", "commit", "chart-type"}
	cmd := &cobra.Command{
		Use:   "versions CHART",
		Short: "List the available versions of a chart",
		Long: `List the versions of a chart that can be passed to --version, newest first.

The source is always asked, without changing the added repositories. A local
chart only has its own version.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, name := range rejected {
				if cmd.Flags().Changed(name) {
					return fmt.Errorf("--%s cannot be used with `show versions`", name)
				}
			}
			source, err := chartSource(chart, args, cmd.UseLine())
			if err != nil {
				return err
			}
			kind := source.Kind()
			if chart.Dir != "" {
				kind = helmchart.SourceLocal
			}
			if kind == helmchart.SourceGit {
				if err := checkVersionsRef(global, source.Ref); err != nil {
					return err
				}
			}
			versions, err := queryVersions(ctx, global, chart, source, kind)
			if err != nil {
				return err
			}
			return printVersions(cmd.OutOrStdout(), versions, devel)
		},
	}
	cmd.Flags().BoolVar(&devel, "devel", false, "also list pre-releases")
	for _, name := range rejected {
		// Hiding the shared flag would also hide it from the other subcommands.
		hidden := *show.PersistentFlags().Lookup(name)
		hidden.Hidden = true
		cmd.Flags().AddFlag(&hidden)
	}
	return cmd
}

func checkVersionsRef(global *options.GlobalOptions, ref string) error {
	parsed, err := parseChartName(ref)
	if err != nil || parsed.Dir != "" {
		return err
	}
	manager, err := newRepoManager(global)
	if err != nil {
		return err
	}
	if found, err := manager.DefaultHasRootChart(parsed.Repo); err != nil || found {
		// The query reports a repo that cannot be read.
		return nil
	}
	return checkRootChart(manager, parsed.Repo)
}

func queryVersions(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, source helmchart.Source, kind helmchart.SourceKind) (*chartVersions, error) {
	ctx, cancel := context.WithTimeout(ctx, versionQueryTimeout)
	defer cancel()
	var versions *chartVersions
	var err error
	if kind == helmchart.SourceGit {
		versions, err = queryGitVersions(ctx, global, chart, source.Ref)
	} else {
		versions, err = queryHelmVersions(ctx, source, kind)
	}
	if err == nil {
		return versions, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("timed out after %s: %w", versionQueryTimeout, err)
	}
	return nil, err
}

func queryHelmVersions(ctx context.Context, source helmchart.Source, kind helmchart.SourceKind) (*chartVersions, error) {
	found, err := helmchart.Versions(ctx, source, kind)
	if err != nil {
		return nil, withAuthHint(err, false)
	}
	versions := &chartVersions{kind: kind}
	for _, v := range found {
		versions.list = append(versions.list, chartVersion{v.Version, v.Prerelease})
		if versions.latest == "" && !v.Prerelease && kind != helmchart.SourceLocal {
			versions.latest = v.Version
		}
	}
	return versions, nil
}

func queryGitVersions(ctx context.Context, global *options.GlobalOptions, chart *options.ChartOptions, chartName string) (*chartVersions, error) {
	ref, err := parseChartName(chartName)
	if err != nil {
		return nil, err
	}
	name := ref.Repo
	url, err := gitRemoteURL(global, name)
	if err != nil {
		return nil, err
	}
	auth, err := chart.GetAuthMethod()
	if err != nil {
		return nil, err
	}
	var found *repo.VersionList
	tags, err := repo.ListRemoteTags(ctx, url, auth)
	if err == nil {
		found, err = tags.ChartVersions(ctx, ref.Dir)
	}
	if err != nil {
		endpoint, endpointErr := transport.NewEndpoint(url)
		return nil, withAuthHint(fmt.Errorf("%s: %w", shownRepo(name), err), endpointErr == nil && endpoint.Protocol == "ssh")
	}
	versions := &chartVersions{kind: helmchart.SourceGit, tags: tags, dir: ref.Dir}
	for _, tag := range found.Versions {
		versions.list = append(versions.list, chartVersion{tag.Version, repo.ClassifyVersion(tag.Version) == repo.KindPrerelease})
	}
	if found.Latest != nil {
		versions.latest = found.Latest.Version
	}
	return versions, nil
}

// gitRemoteURL is the only place that maps the name of an added repo to its source.
func gitRemoteURL(global *options.GlobalOptions, name string) (string, error) {
	manager, err := newRepoManager(global)
	if err != nil {
		return "", err
	}
	path, err := manager.Path(name)
	if errors.Is(err, repo.ErrInvalidName) {
		if hint := query.EscapeHint(name); hint != "" {
			return "", fmt.Errorf("the given Git repository is neither an existing path nor a valid repo name%s", hint)
		}
		if query.HasBareCredentials(name) {
			return "", errors.New("the given chart is neither an existing path nor a valid repo name")
		}
		return "", fmt.Errorf("`%s` is neither an existing path nor a valid repo name", query.PublicURL(name))
	}
	if err != nil {
		return "", err
	}
	remote, err := repo.NewClient(path, repo.NewClientOptions{}).GetRemote()
	if errors.Is(err, git.ErrRepositoryNotExists) || errors.Is(err, os.ErrNotExist) {
		if query.HasBareCredentials(name) {
			return "", withLegacyErr(manager, errors.New("the given chart is neither an existing path nor an added repo"))
		}
		return "", repoNotFoundError(manager, name)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", shownRepo(name), query.RedactError(err, name))
	}
	urls := remote.Config().URLs
	if len(urls) == 0 {
		return "", fmt.Errorf("%s has no remote URL", shownRepo(name))
	}
	return urls[0], nil
}

func shownRepo(name string) string {
	if query.HasBareCredentials(name) {
		return "the given repo"
	}
	return fmt.Sprintf("repo `%s`", name)
}

func withAuthHint(err error, ssh bool) error {
	switch {
	case ssh && (isAccessDenied(err) || errors.Is(err, repo.ErrNoSSHAgent)):
		return fmt.Errorf("%w. The source may need authentication, use --private-key", err)
	case isAccessDenied(err):
		return fmt.Errorf("%w. The source may need authentication, use --username and --password", err)
	}
	return err
}

func isAccessDenied(err error) bool {
	return errors.Is(err, helmchart.ErrAuth) || errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed)
}

func printVersions(out io.Writer, versions *chartVersions, devel bool) error {
	if len(versions.list) == 0 {
		_, err := fmt.Fprintln(out, noVersionTags)
		return err
	}
	type row struct{ version, note string }
	rows := []row{{"VERSION", "NOTE"}}
	width := len("VERSION")
	for _, v := range versions.list {
		if v.prerelease && !devel && versions.kind != helmchart.SourceLocal {
			continue
		}
		var notes []string
		if v.version == versions.latest {
			notes = append(notes, "latest")
		}
		if v.prerelease {
			notes = append(notes, "pre-release")
		}
		version := printable(v.version)
		rows = append(rows, row{version, strings.Join(notes, ", ")})
		width = max(width, utf8.RuneCountInString(version))
	}
	if len(rows) == 1 {
		_, err := fmt.Fprintln(out, "the source has no stable version. use --devel to list pre-releases")
		return err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("%-*s  %s", width, r.version, r.note), " ")); err != nil {
			return err
		}
	}
	return nil
}

// printable keeps a source from sending terminal control sequences in its tag names.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
