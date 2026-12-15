// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"helm.sh/helm/v3/pkg/cli/values"
)

type lintOptions struct {
	*options.GlobalOptions
	*options.ChartOptions
	*configOptions

	helm      *helmOptions
	values    values.Options
	chartDirs []string
}

type configOptions struct {
	Format              string
	resolveImageDigests bool
	noInterpolate       bool
	noNormalize         bool
	noResolvePath       bool
	noConsistency       bool
}

func NewLintCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := lintOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  options.NewChartOptions(globalOptions.GetRepoRootDir()),
		configOptions: &configOptions{},
		helm:          &helmOptions{},
		values:        values.Options{},
		chartDirs:     []string{"."},
	}

	cmd := &cobra.Command{
		Use:   "lint [PATHS]",
		Short: "Lint charts.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				opts.chartDirs = args
			}
			return runLint(ctx, cmd, opts)
		},
	}

	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	addHelmFlags(flags, opts.helm)
	addValueFlags(flags, &opts.values)
	addConfigFlasg(flags, opts.configOptions)

	return cmd
}

func runLint(ctx context.Context, cmd *cobra.Command, opts lintOptions) error {
	pofs := []cli.ProjectOptionsFn{
		cli.WithInterpolation(!opts.noInterpolate),
		cli.WithResolvedPaths(!opts.noResolvePath),
		cli.WithNormalization(!opts.noNormalize),
		cli.WithConsistency(!opts.noConsistency),
		cli.WithDiscardEnvFile,
	}

	lintTeachart := func(chartDir string, forcedType bool) ([]byte, error) {
		// create a temp dir to save rendered files
		tempDir, err := os.MkdirTemp("", "teachart-lint")
		if err != nil {
			return nil, errors.Wrap(err, "Create temp directory error")
		}
		if !opts.Debug {
			defer func() { _ = os.RemoveAll(tempDir) }()
		}

		logrus.Debugf("Temp directory created:%s", tempDir)

		// render templates
		teaChart := opts.GetTeaChart()
		teaChart.TempDir = tempDir
		renderEngine, err := engine.NewRenderEngine(chartDir, teaChart, true)
		if err != nil {
			return nil, errors.Wrap(err, "Create helm engine error")
		}
		files, err := renderEngine.Render(opts.values, true)
		if err != nil {
			err = errors.Wrap(err, "Render chart error")
			if forcedType {
				err = wrongChartTypeError(helmchart.TypeTeaChart, err)
			}
			return nil, err
		}
		if forcedType {
			if err := checkTeachartOutput(files); err != nil {
				return nil, err
			}
		}
		// run compose config
		projectOptions := opts.GetProjectOptions()
		projectOptions.ProjectName = "teachart-lint"
		projectOptions.ConfigPaths = renderEngine.GetConfigPaths(files)
		if len(projectOptions.ConfigPaths) == 0 {
			return nil, errors.New("chart rendered no non-empty Compose files (.yaml or .yml)")
		}
		client, err := compose.NewClient(nil, projectOptions)
		if err != nil {
			return nil, errors.Wrap(err, "Create compose client error")
		}
		return client.Config(ctx, pofs, compose.ConfigOptions{
			Format:              opts.Format,
			ResolveImageDigests: opts.resolveImageDigests,
		})
	}

	lintFn := func(chartDir string) ([]byte, error) {
		chart, err := resolveLintChart(opts, chartDir)
		if err != nil {
			return nil, err
		}
		if chart.chartType == helmchart.TypeHelm {
			return lintHelm(cmd, chart, opts)
		}
		return lintTeachart(chartDir, chart.forced)
	}

	failed := 0
	for _, chartDir := range opts.chartDirs {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "==> Linting %s\n", chartDir)

		content, err := lintFn(chartDir)
		if err != nil {
			cmd.Printf("Error %s\n", err)
			failed++
			continue
		}

		if !opts.Quiet {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", string(content))
		}
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%d chart(s) linted, %d chart(s) failed\n", len(opts.chartDirs), failed)
	if failed > 0 {
		return fmt.Errorf("%d of %d chart(s) failed lint", failed, len(opts.chartDirs))
	}
	return nil
}

func resolveLintChart(opts lintOptions, chartDir string) (*resolvedChart, error) {
	wantedType, err := helmchart.ParseChartType(opts.helm.chartType)
	if err != nil {
		return nil, err
	}
	chartType := wantedType
	if wantedType == helmchart.TypeAuto {
		chartType, err = helmchart.DetectType(chartDir)
		if err != nil {
			return nil, err
		}
	}
	return &resolvedChart{
		path:      chartDir,
		chartType: chartType,
		source: helmchart.Source{
			Ref:      chartDir,
			RepoURL:  opts.URL,
			Username: opts.UserName,
			Password: opts.Password,
		},
		forced: wantedType != helmchart.TypeAuto,
	}, nil
}

func lintHelm(cmd *cobra.Command, chart *resolvedChart, opts lintOptions) ([]byte, error) {
	_, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return nil, err
	}
	printWarnings(cmd.ErrOrStderr(), result)
	return result.MarshalYAML()
}
