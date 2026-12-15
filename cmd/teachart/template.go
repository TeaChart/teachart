// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"helm.sh/helm/v3/pkg/cli/values"
)

type templateOptions struct {
	*options.GlobalOptions
	*options.ChartOptions

	helm          *helmOptions
	showManifests bool
	save          bool
	values        values.Options
	debug         bool
}

func NewTemplateCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := templateOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  &options.ChartOptions{},
		helm:          &helmOptions{},
		values:        values.Options{},
		debug:         globalOptions.Debug,
	}

	cmd := &cobra.Command{
		Use:   "template REPO_NAME",
		Short: "Render templates locally",
		RunE: func(cmd *cobra.Command, args []string) error {
			chart, err := resolveChart(ctx, globalOptions, opts.ChartOptions, opts.helm, args, cmd.UseLine(), "checkout failed")
			if err != nil {
				return err
			}
			if chart.chartType == helmchart.TypeHelm {
				return runTemplateHelm(cmd, chart, opts)
			}
			return runTemplate(cmd, chart, opts)
		},
	}

	flags := cmd.Flags()
	addValueFlags(flags, &opts.values)
	addChartFlags(flags, opts.ChartOptions)
	addHelmFlags(flags, opts.helm)
	flags.BoolVar(&opts.save, "save", false, "save rendered files into the temp dir. default is false")
	flags.BoolVar(&opts.showManifests, "show-manifests", false, "print the rendered Kubernetes manifests instead of the compose YAML, used by standard Helm charts")

	return cmd
}

func runTemplate(cmd *cobra.Command, chart *resolvedChart, opts templateOptions) error {
	renderEngine, err := engine.NewRenderEngine(chart.path, opts.GetTeaChart(), false)
	if err != nil {
		return errors.Wrap(err, "Create helm engine error")
	}
	files, err := renderEngine.Render(opts.values, opts.save)
	if err != nil && chart.forced {
		return wrongChartTypeError(chart.chartType, err)
	}
	if err == nil && chart.forced {
		err = checkTeachartOutput(files)
		if err != nil {
			return err
		}
	}
	for _, fileName := range slices.Sorted(maps.Keys(files)) {
		content := files[fileName]
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n%s\n", fileName, strings.Repeat("-", len(fileName)), content); err != nil {
			return err
		}
	}
	return err
}

func runTemplateHelm(cmd *cobra.Command, chart *resolvedChart, opts templateOptions) error {
	if opts.showManifests {
		rendered, err := renderHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
		if err != nil {
			return err
		}
		if err := checkRenderedManifests(chart, rendered); err != nil {
			return err
		}
		_, err = fmt.Fprint(cmd.OutOrStdout(), rendered.ManifestsYAML())
		return err
	}

	_, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), result)
	content, err := result.MarshalYAML()
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), string(content))
	return err
}
