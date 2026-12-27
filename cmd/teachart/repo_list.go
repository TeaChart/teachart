// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"

	"github.com/gosuri/uitable"
	"github.com/spf13/cobra"
)

type repoListOptions struct {
	*repoOptions
}

func NewRepoListCmd(ctx context.Context, repoOpts *repoOptions) *cobra.Command {
	opts := &repoListOptions{
		repoOptions: repoOpts,
	}

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all chart repos.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRepoList(ctx, cmd, opts)
		},
	}

	return cmd
}

func runRepoList(ctx context.Context, cmd *cobra.Command, opts *repoListOptions) error {
	manager, err := newRepoManager(opts.GlobalOptions)
	if err != nil {
		return err
	}
	warnLegacyErr(cmd.ErrOrStderr(), manager)
	names, err := manager.Names()
	if err != nil {
		return err
	}
	warnUnusedLegacy(cmd.ErrOrStderr(), manager, names)
	repos, err := manager.List()
	if err != nil {
		return err
	}

	table := uitable.New()
	empty := true
	for _, client := range repos {
		remote, err := client.GetRemote()
		if err != nil || len(remote.Config().URLs) == 0 {
			continue
		}
		version, err := client.CurrentVersion()
		if err != nil {
			continue
		}
		if charts, err := client.SubCharts(); err == nil && len(charts) > 0 {
			// The checkout belongs to the chart used last, so it says nothing about the others.
			version = "-"
		}
		if empty {
			table.AddRow("NAME", "URL", "VERSION")
			empty = false
		}
		table.AddRow(client.Name(), remote.Config().URLs[0], version)
	}
	if empty {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), noRepositories)
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), table.String())
	return err
}
