// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

func NewUpgradeCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return newUpgradeCmd(ctx, newInstallOptions(globalOptions))
}

func newUpgradeCmd(ctx context.Context, opts *installOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "upgrade [SERVICE...]",
		Short: "Upgrade an installed chart",
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := release.Read(opts.GetTempDir())
			if errors.Is(err, release.ErrNotFound) {
				return fmt.Errorf("%w, run teachart install first", err)
			}
			if err != nil {
				return err
			}
			if err := opts.applyRelease(cmd.Flags(), args, record); err != nil {
				return err
			}
			return deploy(ctx, cmd, opts, []string{record.Chart.Ref}, record)
		},
	}
	addUpgradeFlags(cmd, opts)
	return cmd
}

func addUpgradeFlags(cmd *cobra.Command, opts *installOptions) {
	f := cmd.Flags()
	f.StringVarP(&opts.Version, "version", "v", "", "Use this chart version instead of the recorded version or commit")
	f.StringVar(&opts.Commit, "commit", "", "Use this Git commit, ignoring --version (Git sources only)")
	f.BoolVar(&opts.resetValues, "reset-values", false, "Discard recorded values before applying new values")
	addAuthFlags(f, opts.ChartOptions)
	addHelmRenderFlags(f, opts.helm)
	opts.removeOrphans = true
	addDeploymentFlags(cmd, opts)
}

func (opts *installOptions) applyRelease(flags *pflag.FlagSet, services []string, r *release.Release) error {
	if flags.Changed("commit") && r.Chart.Source != "git" {
		return fmt.Errorf("--commit requires a git chart source, recorded source is %s", r.Chart.Source)
	}
	repoURL, err := publicRepoURL(r.Chart.RepoURL)
	if err != nil {
		return err
	}
	if r.Chart.Dir {
		opts.Dir = r.Chart.Ref
	}
	opts.URL = repoURL
	opts.helm.expectedSource = r.Chart.Source
	opts.helm.chartType = r.Chart.ChartType
	switch {
	case flags.Changed("commit"):
		opts.Version = ""
	case flags.Changed("version"):
		opts.Commit = ""
	default:
		opts.Version, opts.Commit = r.Chart.Version, r.Chart.Commit
	}
	if !flags.Changed("namespace") {
		opts.helm.namespace = r.Helm.Namespace
	}
	if !flags.Changed("kube-version") {
		opts.helm.kubeVersion = r.Helm.KubeVersion
	}
	if !flags.Changed("publish-all") {
		opts.helm.publishAll = r.Helm.PublishAll
	}
	if !flags.Changed("strict") {
		opts.helm.strict = r.Helm.Strict
	}
	opts.services = r.Services
	if r.Chart.DetectedType == string(helmchart.TypeHelm) {
		opts.helm.previousVolumeOwners = r.VolumeOwners
	}
	if len(services) > 0 {
		opts.services = uniqueServices(services)
	} else if len(r.Services) > 0 {
		opts.recordedSelection = r
	}
	return nil
}
