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
		Use:   "convert CHART|COMPOSE",
		Short: "Convert between Helm charts and Docker Compose projects",
		Long: `Convert a standard Helm chart to Docker Compose, or a Compose YAML file,
Compose directory or teachart chart to Helm. Chart.yaml takes precedence in
directories. Values flags apply when rendering charts.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if input := composeInput(opts, args); input != "" {
				return runToHelm(ctx, cmd, opts, input, nil)
			}
			chart, err := resolveChart(ctx, globalOptions, opts.ChartOptions, opts.helm, args, cmd.UseLine(), "Repo checkout failed")
			if err != nil {
				return err
			}
			if chart.chartType != helmchart.TypeHelm {
				return runToHelm(ctx, cmd, opts, chart.path, chart)
			}
			return runConvert(cmd, chart, opts)
		},
	}

	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	addHelmFlags(flags, opts.helm)
	addValueFlags(flags, &opts.values)
	flags.Lookup("strict").Usage = "fail if any resource or field is skipped"
	flags.StringVarP(&opts.output, "output", "o", "", "output directory (default ./<project>-compose or ./<project>-helm)")
	flags.BoolVar(&opts.force, "force", false, "overwrite the output directory if it exists and is not empty")

	return cmd
}

func runConvert(cmd *cobra.Command, chart *resolvedChart, opts *convertOptions) error {
	output := opts.output
	if output == "" {
		output = opts.GetProjectName() + "-compose"
	}
	outputDir, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	opts.helm.outputDir = outputDir
	_, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), result)

	target, err := checkOutputDir(outputDir, chart.path, opts.force)
	if err != nil {
		return err
	}
	if err := result.Write(target); err != nil {
		return errors.Wrap(err, "Write compose project error")
	}
	if err := result.Prune(target); err != nil {
		return errors.Wrap(err, "Remove stale files error")
	}

	_, err = fmt.Fprintln(cmd.OutOrStdout(), outputDir)
	return err
}

// checkOutputDir returns the directory to write to, with symbolic links and junctions resolved.
func checkOutputDir(outputDir, chartPath string, force bool) (string, error) {
	info, err := os.Stat(outputDir)
	if os.IsNotExist(err) {
		return outputDir, nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("output path %s exists and is not a directory", outputDir)
	}
	target, err := resolvePath(outputDir)
	if err != nil {
		return "", fmt.Errorf("resolve output directory %s: %w", outputDir, err)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return target, nil
	}
	if !force {
		return "", fmt.Errorf("output directory %s is not empty, use --force to overwrite it", outputDir)
	}
	workingDir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for _, protected := range []string{workingDir, chartPath} {
		inside, err := containsPath(outputDir, target, protected)
		if err != nil {
			return "", fmt.Errorf("refusing to remove %s: cannot check whether it contains %s: %w", outputDir, protected, err)
		}
		if inside {
			return "", fmt.Errorf("refusing to remove %s because it contains %s", outputDir, protected)
		}
	}
	return target, nil
}

// containsPath compares directory identity too, because one directory can have several absolute paths.
func containsPath(dir, resolvedDir, name string) (bool, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return false, err
	}
	resolved, err := resolvePath(name)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	dirInfo, err := statIdentity(resolvedDir)
	if err != nil {
		return false, err
	}
	for _, name := range []string{name, resolved} {
		for _, dir := range []string{dir, resolvedDir} {
			if rel, err := filepath.Rel(dir, name); err == nil && !isOutsideOf(rel) {
				return true, nil
			}
		}
		for {
			info, err := statIdentity(name)
			if err != nil {
				return false, err
			}
			if os.SameFile(info, dirInfo) {
				return true, nil
			}
			parent := filepath.Dir(name)
			if parent == name {
				break
			}
			name = parent
		}
	}
	return false, nil
}

func statIdentity(name string) (os.FileInfo, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	// SameFile reports false instead of an error if Windows cannot read the file ID.
	if !os.SameFile(info, info) {
		return nil, fmt.Errorf("cannot identify %s", name)
	}
	return info, nil
}

func isOutsideOf(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
