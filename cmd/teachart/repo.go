// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
)

const noRepositories = "no repositories. use `repo add` to add repos"

type repoOptions struct {
	*options.GlobalOptions
}

func newRepoManager(global *options.GlobalOptions) (*repo.Manager, error) {
	root, err := global.RepoRootDir()
	if err != nil {
		return nil, err
	}
	return repo.NewManager(root, app.DefaultRemoteName).WithLegacy(global.LegacyRepoRootDir()), nil
}

func withLegacyErr(manager *repo.Manager, err error) error {
	if legacyErr := manager.LegacyErr(); legacyErr != nil {
		return fmt.Errorf("%w (%w)", err, legacyErr)
	}
	return err
}

func warnLegacyErr(w io.Writer, manager *repo.Manager) {
	if err := manager.LegacyErr(); err != nil {
		_, _ = fmt.Fprintf(w, "WARNING: %v\n", err)
	}
}

func warnUnusedLegacy(w io.Writer, manager *repo.Manager, names []string) {
	for _, path := range manager.UnusedLegacy(names) {
		_, _ = fmt.Fprintf(w, "WARNING: legacy repo %s is not used, a repo with the same name exists in the new location\n", path)
	}
}

func NewRepoCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := &repoOptions{
		GlobalOptions: globalOptions,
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
