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
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/repo"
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
		ChartOptions:  options.NewChartOptions(),
		configOptions: &configOptions{},
		helm:          &helmOptions{},
		values:        values.Options{},
	}

	rejected := []string{"version", "commit", "private-key"}
	cmd := &cobra.Command{
		Use:   "lint [PATHS]",
		Short: "Lint local charts.",
		Long: `Lint local charts. If neither PATHS nor --dir is given, lint the current directory.

Only local charts are checked. To check a particular version of a chart, first
get the files of that version, then pass their path.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, name := range rejected {
				if cmd.Flags().Changed(name) {
					return fmt.Errorf("--%s cannot be used with `lint`, which only checks local charts", name)
				}
			}
			if err := opts.helm.checkIngress(cmd.Flags()); err != nil {
				return err
			}
			opts.chartDirs = args
			if opts.Dir != "" {
				opts.chartDirs = append(opts.chartDirs, opts.Dir)
			}
			if len(opts.chartDirs) == 0 {
				opts.chartDirs = []string{"."}
			}
			return runLint(ctx, cmd, opts)
		},
	}

	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	flags.Lookup("dir").Usage = "additional chart directory to lint, appended to PATHS"
	flags.Lookup("repo").Usage = "Helm repository or registry whose host --username and --password are used for when fetching dependencies"
	flags.Lookup("password").Usage = "password for chart repo"
	for _, name := range rejected {
		flags.Lookup(name).Hidden = true
	}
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

	lintTeachart := func(chart *resolvedChart) ([]byte, error) {
		teaChart := opts.GetTeaChart()
		chart.fetchGit = gitFetcher(ctx, opts.GlobalOptions, repo.DependencySource{})
		renderEngine, err := chart.teaChartEngine(teaChart, true)
		if err != nil {
			return nil, err
		}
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
		teaChart.TempDir = tempDir
		files, err := renderEngine.Render(opts.values, true)
		if err != nil {
			err = errors.Wrap(err, "Render chart error")
			if chart.forced {
				err = wrongChartTypeError(helmchart.TypeTeaChart, err)
			}
			return nil, err
		}
		if chart.forced {
			if err := checkTeachartOutput(files); err != nil {
				return nil, err
			}
		}
		// run compose config
		projectOptions := opts.GetProjectOptions()
		projectOptions.ProjectName = "teachart-lint"
		projectOptions.ConfigPaths, err = renderedConfigPaths(renderEngine, files)
		if err != nil {
			return nil, err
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
		return lintTeachart(chart)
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
