// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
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

	helm     *helmOptions
	values   values.Options
	services []string
}

type createOptions struct {
	Pull          string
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
	replicas      map[string]int
}

type startOptions struct {
	noStart     bool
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
		Use:   "install REPO_NAME [SERVICE...]",
		Short: "Install a chart",
		PreRunE: compose_cmd.AdaptCmd(func(ctx context.Context, cmd *cobra.Command, args []string) error {
			create.timeChanged = cmd.Flags().Changed("timeout")
			return validateFlags(opts)
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			chartArgs, services := splitInstallArgs(opts.Dir, args)
			opts.services = services
			chart, err := resolveChart(ctx, globalOptions, opts.ChartOptions, opts.helm, chartArgs, cmd.UseLine(), "Repo checkout failed")
			if err != nil {
				return err
			}
			if chart.chartType == helmchart.TypeHelm {
				return runInstallHelm(ctx, cmd, chart, opts)
			}

			renderEngine, err := engine.NewRenderEngine(chart.path, opts.GetTeaChart(), false)
			if err != nil {
				return errors.Wrap(err, "Create helm engine error")
			}
			return runInstall(ctx, renderEngine, opts, chart.forced)
		},
	}
	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	flags.Lookup("dir").Usage = "local chart directory, equivalent to passing the path as REPO_NAME. All positional arguments are then SERVICE names"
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
	if opts.noStart && opts.wait {
		return fmt.Errorf("--no-start and --wait cannot be used together")
	}
	switch opts.Pull {
	case "policy", "always", "missing", "never":
	default:
		return fmt.Errorf("invalid value for --pull: %q (expected policy, always, missing, or never)", opts.Pull)
	}
	opts.replicas = make(map[string]int, len(opts.scale))
	for _, value := range opts.scale {
		name, count, ok := strings.Cut(value, "=")
		if !ok || name == "" {
			return fmt.Errorf("invalid --scale %q: expected SERVICE=NUM", value)
		}
		n, err := strconv.Atoi(count)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid --scale %q: NUM must be a non-negative integer", value)
		}
		opts.replicas[name] = n
	}
	return nil
}

func (c *createOptions) adjustProject(project *types.Project) error {
	for name := range c.replicas {
		if _, ok := project.Services[name]; !ok {
			return fmt.Errorf("invalid --scale: unknown service %q", name)
		}
	}
	for name, service := range project.Services {
		if c.Pull != "policy" {
			service.PullPolicy = c.Pull
		}
		if n, ok := c.replicas[name]; ok {
			service.SetScale(n)
		}
		project.Services[name] = service
	}
	return nil
}

func renderedConfigPaths(renderEngine engine.RenderEngine, files map[string]string) ([]string, error) {
	paths := renderEngine.GetConfigPaths(files)
	if len(paths) == 0 {
		return nil, errors.New("chart rendered no non-empty Compose files (.yaml or .yml)")
	}
	return paths, nil
}

func runInstall(ctx context.Context, renderEngine engine.RenderEngine, opts *installOptions, forcedType bool) error {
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

	projectOptions := opts.GetProjectOptions()
	projectOptions.ConfigPaths, err = renderedConfigPaths(renderEngine, files)
	if err != nil {
		return err
	}
	client, err := compose.NewClient(opts.services, projectOptions)
	if err != nil {
		return errors.Wrap(err, "Create compose client error")
	}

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

	client, err := compose.NewClient(opts.services, projectOptions)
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
	if err := client.Up(ctx, compose.UpOptions{
		Create:        create,
		Start:         start,
		NoStart:       opts.noStart,
		AdjustProject: opts.adjustProject,
	}); err != nil {
		return errors.Wrap(err, "Execute docker compose up error")
	}
	return nil
}
