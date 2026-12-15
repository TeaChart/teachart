// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

type repoAddOptions struct {
	*repoOptions
	*options.ChartOptions

	force bool
}

func NewRepoAddCmd(ctx context.Context, repoOpts *repoOptions) *cobra.Command {
	opts := &repoAddOptions{
		repoOptions:  repoOpts,
		ChartOptions: options.NewChartOptions(repoOpts.GetRepoRootDir()),
	}

	cmd := &cobra.Command{
		Use:   "add NAME URL",
		Short: "Add a chart repo.",
		Args:  ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.URL = args[1]

			return runRepoAdd(ctx, cmd, opts.manager, opts)
		},
	}

	flags := cmd.Flags()
	addAuthFlags(flags, opts.ChartOptions)
	flags.BoolVarP(&opts.force, "force", "f", false, "overwrite the repo if it already exists.")

	return cmd
}

func runRepoAdd(ctx context.Context, cmd *cobra.Command, manager *repo.Manager, opts *repoAddOptions) error {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "adding repo `%s` from %s\n", opts.Name, opts.URL)
	auth, err := opts.GetAuthMethod()
	if err != nil {
		return err
	}
	version, err := manager.Add(ctx, opts.Name, opts.URL, repo.AddOptions{Auth: auth, Force: opts.force})
	if errors.Is(err, repo.ErrRepoExists) {
		return fmt.Errorf("repo `%s` already exists. %s", opts.Name, "use --force/-f to overwrite the repo.")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "repo `%s` added, checked out %s\n", opts.Name, version)
	return err
}
