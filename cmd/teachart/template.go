// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/engine/helm"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
	"helm.sh/helm/v3/pkg/cli/values"
)

type templateOptions struct {
	*options.GlobalOptions
	*options.ChartOptions

	helm          *helmOptions
	showManifests bool
	save          bool
	values        values.Options
}

func NewTemplateCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := templateOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  &options.ChartOptions{},
		helm:          &helmOptions{},
		values:        values.Options{},
	}

	cmd := &cobra.Command{
		Use:   "template REPO_NAME",
		Short: "Render templates locally",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.helm.checkIngress(cmd.Flags()); err != nil {
				return err
			}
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
	renderEngine, err := chart.teaChartEngine(opts.GetTeaChart(), false)
	if err != nil {
		return err
	}
	files, err := renderEngine.Render(opts.values, false)
	if err == nil && opts.save {
		err = saveRendered(renderEngine, opts.GetTempDir(), files)
	}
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

func saveRendered(renderEngine engine.RenderEngine, tempDir string, files map[string]string) error {
	outputs, err := renderEngine.Outputs(files)
	if err != nil {
		return err
	}
	if len(outputs) == 0 {
		return tightenExistingTempDir(tempDir)
	}
	if err := release.EnsureTempDir(tempDir); err != nil {
		return err
	}
	return helm.WriteFiles(tempDir, outputs)
}

func tightenExistingTempDir(tempDir string) error {
	if _, err := os.Stat(tempDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return release.EnsureTempDir(tempDir)
}

func runTemplateHelm(cmd *cobra.Command, chart *resolvedChart, opts templateOptions) error {
	if opts.showManifests && !opts.save {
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

	if opts.save {
		opts.helm.outputDir = opts.GetTempDir()
	}
	rendered, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), result)
	content, err := result.MarshalYAML()
	if err != nil {
		return err
	}
	if opts.save {
		if err := release.EnsureTempDir(opts.GetTempDir()); err != nil {
			return err
		}
		if err := result.Write(opts.GetTempDir()); err != nil {
			return err
		}
	}
	output := string(content)
	if opts.showManifests {
		output = rendered.ManifestsYAML()
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), output)
	return err
}
