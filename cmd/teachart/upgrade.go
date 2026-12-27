// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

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
		Long: `Upgrade an installed chart, reusing its recorded source, version, values and
service selection.

With --rollback-on-failure, an upgrade that fails after it started to change the
project returns to the revision that was deployed before, like
` + "`teachart rollback`" + `. The command still fails. Without --wait, a service that
exits or becomes unhealthy after it started may not count as a failure. Data in
volumes is not restored.

With --dry-run, print how the upgrade would change the generated files, without
changing the project directory or containers. Only the syntax of deployment flags
such as --pull or --scale is checked. They have no effect on the preview, which
covers all generated files even if services are named.

` + previewHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.showSecrets && !opts.dryRun {
				return errors.New("--show-secrets requires --dry-run")
			}
			record, err := readInstalled(opts.GetTempDir())
			if err != nil {
				return err
			}
			if opts.dryRun {
				return previewUpgrade(ctx, cmd, opts, args, record)
			}
			if opts.rollbackOnFailure {
				if err := checkRollbackOnFailure(opts, record); err != nil {
					return err
				}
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

func readInstalled(tempDir string) (*release.Release, error) {
	record, err := release.Read(tempDir)
	if errors.Is(err, release.ErrNotFound) {
		return nil, fmt.Errorf("%w, run teachart install first", err)
	}
	return record, err
}

func checkRollbackOnFailure(opts *installOptions, record *release.Release) error {
	tempDir, err := filepath.Abs(opts.GetTempDir())
	if err != nil {
		return err
	}
	history, err := release.LoadHistory(tempDir)
	if err != nil {
		return fmt.Errorf("read release history: %w", err)
	}
	target, err := currentTarget(history, record)
	if err == nil {
		err = checkRollback(opts.GetProjectName(), tempDir, target)
	}
	if err != nil {
		return fmt.Errorf("cannot upgrade with --rollback-on-failure: %w\nleave out --rollback-on-failure to upgrade as usual", err)
	}
	return nil
}

func addUpgradeFlags(cmd *cobra.Command, opts *installOptions) {
	f := cmd.Flags()
	addUpgradeRenderFlags(f, opts)
	f.BoolVar(&opts.dryRun, "dry-run", false, "Print the changes to the generated files without upgrading. Deployment flags have no effect")
	f.BoolVar(&opts.rollbackOnFailure, "rollback-on-failure", false, "Return to the current revision if the upgrade fails. Add --wait to also detect services that exit or are unhealthy after starting. Data in volumes is not restored. Incompatible with --no-start.")
	opts.removeOrphans = true
	addContainerFlags(cmd, opts)
}

func addUpgradeRenderFlags(f *pflag.FlagSet, opts *installOptions) {
	f.StringVarP(&opts.Version, "version", "v", "", "Use this chart version instead of the recorded version or commit")
	f.StringVar(&opts.Commit, "commit", "", "Use this Git commit, ignoring --version (Git sources only)")
	f.BoolVar(&opts.resetValues, "reset-values", false, "Discard recorded values before applying new values")
	f.BoolVar(&opts.showSecrets, "show-secrets", false, "Do not mask secrets in the printed changes")
	addAuthFlags(f, opts.ChartOptions)
	addHelmRenderFlags(f, opts.helm)
	addValueFlags(f, &opts.values)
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
	opts.helm.recordedSource = r.Chart.Source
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
	if !flags.Changed("ingress") {
		opts.helm.ingress = r.Helm.Ingress
	}
	if !flags.Changed("ingress-http-port") && r.Helm.IngressHTTPPort != 0 {
		opts.helm.ingressHTTPPort = r.Helm.IngressHTTPPort
	}
	if !flags.Changed("ingress-https-port") && r.Helm.IngressHTTPSPort != 0 {
		opts.helm.ingressHTTPSPort = r.Helm.IngressHTTPSPort
	}
	if err := opts.helm.checkIngress(flags); err != nil {
		return err
	}
	opts.services = r.Services
	if r.Chart.DetectedType == string(helmchart.TypeHelm) {
		opts.helm.previousVolumeOwners = r.VolumeOwners
		opts.helm.previousSubPathVolumes = r.SubPathVolumes
	}
	if len(services) > 0 {
		opts.services = uniqueServices(services)
	} else if len(r.Services) > 0 {
		opts.recordedSelection = r
	}
	return nil
}
