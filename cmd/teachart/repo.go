// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

const noRepositories = "no repositories. use `repo add` to add repos"

type repoOptions struct {
	*options.GlobalOptions

	manager *repo.Manager
}

func NewRepoCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := &repoOptions{
		GlobalOptions: globalOptions,
		manager:       repo.NewManager(globalOptions.GetRepoRootDir(), app.DefaultRemoteName),
	}

	cmd := &cobra.Command{
		Use:   "repo add|remove|list|update",
		Short: "Add, remove, list or update chart repos.",
		Args:  NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(
		NewRepoAddCmd(ctx, opts),
		NewRepoRemoveCmd(ctx, opts),
		NewRepoListCmd(ctx, opts),
		NewRepoUpdateCmd(ctx, opts),
	)

	return cmd
}
