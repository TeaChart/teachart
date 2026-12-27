// Copyright © 2026 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

func NewRepoUpdateCmd(ctx context.Context, opts *repoOptions) *cobra.Command {
	chart := options.NewChartOptions()
	cmd := &cobra.Command{
		Use:   "update [NAME...]",
		Short: "Fetch the default branch and all tags for selected or all chart repos.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRepoUpdate(ctx, cmd, opts, chart, args)
		},
	}
	addAuthFlags(cmd.Flags(), chart)
	return cmd
}

func runRepoUpdate(ctx context.Context, cmd *cobra.Command, opts *repoOptions, chart *options.ChartOptions, names []string) error {
	for _, name := range names {
		if err := repo.ValidateName(name); err != nil {
			return err
		}
	}
	manager, err := newRepoManager(opts.GlobalOptions)
	if err != nil {
		return err
	}
	warnLegacyErr(cmd.ErrOrStderr(), manager)
	if len(names) == 0 {
		names, err = manager.Names()
		if err != nil {
			return err
		}
		if len(names) == 0 {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), noRepositories)
			return err
		}
	}
	warnUnusedLegacy(cmd.ErrOrStderr(), manager, names)
	auth, err := chart.GetAuthMethod()
	if err != nil {
		return err
	}
	var failed []string
	for _, name := range names {
		tag, err := manager.Update(ctx, name, auth)
		var charts []string
		if err == nil {
			charts, err = manager.SubChartRefs(name)
		}
		if err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "repo `%s` update failed: %v\n", name, err)
			failed = append(failed, name)
			continue
		}
		if len(charts) > 0 {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "repo `%s` updated, available charts:\n%s\n", name, chartRefList(charts))
			continue
		}
		if tag == "" {
			tag = "none"
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "repo `%s` updated, latest tag: %s\n", name, tag)
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to update repos: %s", strings.Join(failed, ", "))
	}
	return nil
}
