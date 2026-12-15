// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"helm.sh/helm/v3/pkg/cli/values"
)

type installOptions struct {
	*options.GlobalOptions
	*options.ChartOptions
	*createOptions
	*startOptions

	helm   *helmOptions
	values values.Options
}

type createOptions struct {
	Pull          string
	pullChanged   bool
	removeOrphans bool
	ignoreOrphans bool
	forceRecreate bool
	noRecreate    bool
	recreateDeps  bool
	noInherit     bool
	timeChanged   bool
	timeout       int
	quietPull     bool
	scale         []string
}

type startOptions struct {
	noStart     bool
	noDeps      bool
	noColor     bool
	noPrefix    bool
	timestamp   bool
	wait        bool
	waitTimeout int
}

func (c *createOptions) recreateStrategy() string {
	if c.noRecreate {
		return api.RecreateNever
	}
	if c.forceRecreate {
		return api.RecreateForce
	}
	return api.RecreateDiverged
}

func (c *createOptions) dependenciesRecreateStrategy() string {
	if c.noRecreate {
		return api.RecreateNever
	}
	if c.recreateDeps {
		return api.RecreateForce
	}
	return api.RecreateDiverged
}

func (c *createOptions) getTimeOut() *time.Duration {
	if c.timeChanged {
		t := time.Duration(c.timeout) * time.Second
		return &t
	}
	return nil
}

func (s *startOptions) GetWaitTimeOut() time.Duration {
	return time.Duration(s.waitTimeout) * time.Second
}

func NewInstallCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	create := &createOptions{}
	start := &startOptions{}
	opts := &installOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  options.NewChartOptions(globalOptions.GetRepoRootDir()),
		createOptions: create,
		startOptions:  start,
		helm:          &helmOptions{},
		values:        values.Options{},
	}

	cmd := &cobra.Command{
		Use:   "install REPO_NAME",
		Short: "Install a chart",
		PreRunE: compose_cmd.AdaptCmd(func(ctx context.Context, cmd *cobra.Command, args []string) error {
			create.pullChanged = cmd.Flags().Changed("pull")
			create.timeChanged = cmd.Flags().Changed("timeout")
			return validateFlags(opts)
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			chart, err := resolveChart(ctx, globalOptions, opts.ChartOptions, opts.helm, args, cmd.UseLine(), "Repo checkout failed")
			if err != nil {
				return err
			}
			if chart.chartType == helmchart.TypeHelm {
				return runInstallHelm(ctx, cmd, chart, opts)
			}

			// TODO: support apply services
			services := []string{}

			client, err := compose.NewClient(services, opts.GetProjectOptions())
			if err != nil {
				return errors.Wrap(err, "Create compose client error")
			}
			renderEngine, err := engine.NewRenderEngine(chart.path, opts.GetTeaChart(), false)
			if err != nil {
				return errors.Wrap(err, "Create helm engine error")
			}
			return runInstall(ctx, client, renderEngine, opts, chart.forced)
		},
	}
	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	addHelmFlags(flags, opts.helm)
	addValueFlags(flags, &opts.values)
	addCreateFlags(flags, opts.createOptions)
	addStartFlags(flags, opts.startOptions)

	return cmd
}

func validateFlags(opts *installOptions) error {
	if opts.forceRecreate && opts.noRecreate {
		return fmt.Errorf("--force-recreate and --no-recreate are incompatible")
	}
	if opts.recreateDeps && opts.noRecreate {
		return fmt.Errorf("--always-recreate-deps and --no-recreate are incompatible")
	}
	return nil
}

func runInstall(ctx context.Context, client *compose.Client, renderEngine engine.RenderEngine, opts *installOptions, forcedType bool) error {
	// render templates
	files, err := renderEngine.Render(opts.values, true)
	if err != nil {
		err = errors.Wrap(err, "Render chart error")
		if forcedType {
			err = wrongChartTypeError(helmchart.TypeTeaChart, err)
		}
		return err
	}
	if forcedType {
		if err := checkTeachartOutput(files); err != nil {
			return err
		}
	}

	// set config paths
	client.ConfigPaths = renderEngine.GetConfigPaths(files)

	if err := composeUp(ctx, client, opts); err != nil {
		return err
	}

	// show notes
	var notesBuffer bytes.Buffer
	for fileName, content := range files {
		if strings.HasSuffix(fileName, app.DefaultNotesFileName) {
			// If buffer contains data, add newline before adding more
			if notesBuffer.Len() > 0 {
				notesBuffer.WriteString("\n")
			}
			notesBuffer.WriteString(content)
		}
	}
	if notesBuffer.Len() > 0 {
		fmt.Println(notesBuffer.String())
	}
	return nil
}

func runInstallHelm(ctx context.Context, cmd *cobra.Command, chart *resolvedChart, opts *installOptions) error {
	rendered, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return err
	}
	printWarnings(cmd.ErrOrStderr(), result)

	tempDir := opts.GetTempDir()
	if err := os.RemoveAll(tempDir); err != nil {
		return errors.Wrap(err, "Remove temp directory error")
	}
	if err := result.Write(tempDir); err != nil {
		return errors.Wrap(err, "Write compose project error")
	}

	// compose resolves the relative ./files/... paths against the project directory
	projectOptions := opts.GetProjectOptions()
	projectOptions.ProjectDir = tempDir
	projectOptions.ConfigPaths = []string{filepath.Join(tempDir, "compose.yaml")}

	// TODO: support apply services
	client, err := compose.NewClient([]string{}, projectOptions)
	if err != nil {
		return errors.Wrap(err, "Create compose client error")
	}
	if err := composeUp(ctx, client, opts); err != nil {
		return err
	}

	if rendered.Notes != "" {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), rendered.Notes)
		return err
	}
	return nil
}

func composeUp(ctx context.Context, client *compose.Client, opts *installOptions) error {
	create := api.CreateOptions{
		RemoveOrphans:        opts.removeOrphans,
		IgnoreOrphans:        opts.ignoreOrphans,
		Recreate:             opts.recreateStrategy(),
		RecreateDependencies: opts.dependenciesRecreateStrategy(),
		Inherit:              !opts.noInherit,
		Timeout:              opts.getTimeOut(),
		QuietPull:            opts.quietPull,
	}
	start := api.StartOptions{
		Wait:        opts.wait,
		WaitTimeout: opts.GetWaitTimeOut(),
	}
	if err := client.Up(ctx, create, start); err != nil {
		return errors.Wrap(err, "Execute docker compose up error")
	}
	return nil
}
