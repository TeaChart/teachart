// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"io"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func NewShowCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Inspect a chart's default values and metadata",
	}
	chartOptions := &options.ChartOptions{}
	helm := &helmOptions{}
	addChartFlags(cmd.PersistentFlags(), chartOptions)
	addChartTypeFlag(cmd.PersistentFlags(), helm)

	showFile := func(name string) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			resolved, err := resolveChart(ctx, globalOptions, chartOptions, helm, args, cmd.UseLine(), "checkout failed")
			if err != nil {
				return err
			}
			return writeChartFile(cmd.OutOrStdout(), resolved.path, name)
		}
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "values REPO_NAME",
		Short: "Print the chart's default values.yaml",
		Args:  cobra.MaximumNArgs(1),
		RunE:  showFile("values.yaml"),
	}, &cobra.Command{
		Use:   "chart REPO_NAME",
		Short: "Print the chart's Chart.yaml",
		Args:  cobra.MaximumNArgs(1),
		RunE:  showFile("Chart.yaml"),
	}, newShowVersionsCmd(ctx, globalOptions, cmd, chartOptions))
	return cmd
}

func writeChartFile(out io.Writer, chartPath, name string) error {
	chart, err := loader.Load(chartPath)
	if err != nil {
		return err
	}
	for _, file := range chart.Raw {
		if file.Name == name {
			_, err := out.Write(file.Data)
			return err
		}
	}
	return nil
}
