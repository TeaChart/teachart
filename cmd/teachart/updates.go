// Copyright © 2026 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/spf13/pflag"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/repo"
)

const cannotTell = "Cannot tell whether an update is available: "

type updateOptions struct {
	options.ChartOptions
	check bool
	devel bool
}

func (o *updateOptions) validate(flags *pflag.FlagSet) error {
	if o.check {
		return nil
	}
	for _, name := range []string{"devel", "username", "password", "private-key"} {
		if flags.Changed(name) {
			return fmt.Errorf("--%s requires --check-updates", name)
		}
	}
	return nil
}

// updateCheckError leaves out the reason, which is already part of the status output.
type updateCheckError struct {
	cause error
}

func (e *updateCheckError) Error() string {
	return "cannot check for updates, see the reason in the status output"
}

func (e *updateCheckError) Unwrap() error { return e.cause }

func updateStatus(ctx context.Context, global *options.GlobalOptions, opts *updateOptions, r *release.Release) (string, error) {
	c := r.Chart
	kind, err := recordedKind(c)
	if err != nil {
		return "", err
	}
	source := helmchart.Source{Ref: c.Ref, RepoURL: c.RepoURL, Username: opts.UserName, Password: opts.Password}
	versions, err := queryVersions(ctx, global, &opts.ChartOptions, source, kind)
	if err != nil {
		return "", err
	}
	if len(versions.list) == 0 {
		return cannotTell + noVersionTags + "\n", nil
	}
	target := versions.latest
	if opts.devel || kind == helmchart.SourceLocal {
		target = versions.list[0].version
	}
	if target == "" {
		return cannotTell + "the source has no stable version. use --devel to include pre-releases\n", nil
	}

	text := fmt.Sprintf("Latest version: %s\n", printable(target))
	current, err := versions.current(ctx, c)
	if err != nil {
		return "", err
	}
	if current == "" {
		return text + cannotTell + "no version tag of the source points to the installed commit\n", nil
	}
	newer, known, err := versions.newer(ctx, c, current, target)
	switch {
	case err != nil:
		return "", err
	case !known:
		return text + cannotTell + fmt.Sprintf("the installed version %s cannot be compared with it\n", printable(current)), nil
	case !newer:
		return text + "Up to date\n", nil
	}
	text += fmt.Sprintf("Update available: %s -> %s, ", printable(current), printable(target))
	upgrade := upgradeCommand(global.GetProjectName(), r.Project)
	switch {
	case kind == helmchart.SourceOCI && helmchart.PinnedReference(c.Ref):
		text += "but the version is fixed in the source address. Install again with the new address"
	case kind == helmchart.SourceLocal:
		text += fmt.Sprintf("run `%s`", upgrade)
	default:
		text += fmt.Sprintf("run `%s --version %s`", upgrade, shellQuote(printable(target)))
	}
	return text + "\n", nil
}

func recordedKind(c release.Chart) (helmchart.SourceKind, error) {
	if c.Dir {
		return helmchart.SourceLocal, nil
	}
	for _, kind := range []helmchart.SourceKind{helmchart.SourceLocal, helmchart.SourceRepo, helmchart.SourceOCI, helmchart.SourceGit} {
		if c.Source == kind.String() {
			return kind, nil
		}
	}
	return 0, fmt.Errorf("unknown chart source %q", c.Source)
}

// current returns an empty version if no tag points to the installed commit.
func (v *chartVersions) current(ctx context.Context, c release.Chart) (string, error) {
	if v.kind != helmchart.SourceGit {
		return c.ChartVersion, nil
	}
	if c.Commit == "" && c.Version != "" && c.Version != "latest" {
		return v.tags.RequestedVersion(v.dir, c.Version), nil
	}
	tag, err := v.tags.CurrentChart(ctx, v.dir, c.ResolvedCommit)
	if err != nil || tag == nil {
		return "", err
	}
	return tag.Version, nil
}

func (v *chartVersions) newer(ctx context.Context, c release.Chart, current, target string) (newer, known bool, err error) {
	if current == target {
		return false, true, nil
	}
	if order, ok := repo.CompareVersions(target, current); ok {
		return order > 0, true, nil
	}
	if v.kind != helmchart.SourceGit {
		// Helm accepts versions such as `1`, which are not versions as a Git tag.
		installed, installedErr := semver.NewVersion(current)
		available, availableErr := semver.NewVersion(target)
		if installedErr != nil || availableErr != nil {
			return false, false, nil
		}
		return available.GreaterThan(installed), true, nil
	}
	position := func(version string) int {
		return slices.IndexFunc(v.list, func(listed chartVersion) bool { return listed.version == version })
	}
	installed, available := position(current), position(target)
	if installed < 0 || available < 0 {
		return false, false, nil
	}
	same, err := v.tags.Current(ctx, []repo.TagCandidate{{Name: target, Version: target}}, c.ResolvedCommit)
	return same == nil && available < installed, true, err
}

func upgradeCommand(projectName, recorded string) string {
	if projectName == recorded {
		return "teachart upgrade"
	}
	return fmt.Sprintf("teachart -p %s upgrade", shellQuote(recorded))
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9._+/:@%=-]+$`)

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
