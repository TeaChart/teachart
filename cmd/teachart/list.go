// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/options"
)

func NewListCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List projects deployed by TeaChart",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := compose.NewClient(nil, globalOptions.GetProjectOptions())
			if err != nil {
				return err
			}
			projects, err := client.List(ctx)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			if _, err := fmt.Fprintln(w, "NAME\tCHART\tCHART VERSION\tSTATUS"); err != nil {
				return err
			}
			for _, p := range projects {
				if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Name, p.Chart, p.ChartVersion, p.Status); err != nil {
					return err
				}
			}
			return w.Flush()
		},
	}
}
