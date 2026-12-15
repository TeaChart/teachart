// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"helm.sh/helm/v3/pkg/cli/values"
)

type convertOptions struct {
	*options.GlobalOptions
	*options.ChartOptions

	helm   *helmOptions
	values values.Options
	output string
	force  bool
}

func NewConvertCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := &convertOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  options.NewChartOptions(globalOptions.GetRepoRootDir()),
		helm:          &helmOptions{},
		values:        values.Options{},
	}

	cmd := &cobra.Command{
		Use:   "convert CHART",
		Short: "Convert a standard Helm chart to a docker compose project",
		RunE: func(cmd *cobra.Command, args []string) error {
			chart, err := resolveChart(ctx, globalOptions, opts.ChartOptions, opts.helm, args, cmd.UseLine(), "Repo checkout failed")
			if err != nil {
				return err
			}
			if chart.chartType != helmchart.TypeHelm {
				return fmt.Errorf("%s is not a standard Helm chart, convert only supports standard Helm charts", chart.path)
			}
			return runConvert(cmd, chart, opts)
		},
	}

	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	addHelmFlags(flags, opts.helm)
	addValueFlags(flags, &opts.values)
	flags.StringVarP(&opts.output, "output", "o", "", "output directory. default is ./<release>-compose")
	flags.BoolVar(&opts.force, "force", false, "overwrite the output directory if it exists and is not empty")

	return cmd
}

func runConvert(cmd *cobra.Command, chart *resolvedChart, opts *convertOptions) error {
	_, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), result)

	output := opts.output
	if output == "" {
		output = opts.GetProjectName() + "-compose"
	}
	outputDir, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	if err := prepareOutputDir(outputDir, chart.path, opts.force); err != nil {
		return err
	}
	if err := result.Write(outputDir); err != nil {
		return errors.Wrap(err, "Write compose project error")
	}

	_, err = fmt.Fprintln(cmd.OutOrStdout(), outputDir)
	return err
}

func prepareOutputDir(outputDir, chartPath string, force bool) error {
	info, err := os.Stat(outputDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("output path %s exists and is not a directory", outputDir)
	}
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if !force {
		return fmt.Errorf("output directory %s is not empty, use --force to overwrite it", outputDir)
	}

	if err := refuseToRemove(outputDir, chartPath); err != nil {
		return err
	}
	return os.RemoveAll(outputDir)
}

func refuseToRemove(outputDir, chartPath string) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	for _, protected := range []string{workingDir, chartPath} {
		rel, err := filepath.Rel(outputDir, protected)
		if err != nil {
			continue
		}
		if !isOutsideOf(rel) {
			return fmt.Errorf("refusing to remove %s because it contains %s", outputDir, protected)
		}
	}
	return nil
}

func isOutsideOf(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
