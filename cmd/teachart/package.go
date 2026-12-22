// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
)

func NewPackageCmd(_ context.Context, _ *options.GlobalOptions) *cobra.Command {
	var destination string
	cmd := &cobra.Command{
		Use:   "package CHART_DIR",
		Short: "Package a TeaChart chart directory into a chart archive.",
		Long: `Package a TeaChart chart directory into <name>-<version>.tgz, which can be published in a Helm repository.

Dependencies with a file:// repository must be in charts/. Other missing dependencies are fetched when the chart is used.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := helmchart.Package(args[0], destination)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Successfully packaged chart and saved it to: %s\n", path)
			return err
		},
	}
	cmd.Flags().StringVarP(&destination, "destination", "d", ".", "directory to write the package to, created if missing")
	return cmd
}
