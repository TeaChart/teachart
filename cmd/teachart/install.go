// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"slices"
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
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/engine"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/repo"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/cli/values"
	"helm.sh/helm/v3/pkg/getter"
)

type installOptions struct {
	*options.GlobalOptions
	*options.ChartOptions
	*createOptions
	*startOptions

	helm              *helmOptions
	values            values.Options
	services          []string
	recordedSelection *release.Release
	serviceIdentities map[string]release.ServiceIdentity
	volumeOwners      map[string]string
	subPathVolumes    map[string][]string
	resetValues       bool
	dryRun            bool
	showSecrets       bool
	rollbackOnFailure bool

	newClient func(services []string, projectOptions *compose_cmd.ProjectOptions) (composeClient, error)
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

func newInstallOptions(globalOptions *options.GlobalOptions) *installOptions {
	return &installOptions{
		GlobalOptions: globalOptions,
		ChartOptions:  options.NewChartOptions(),
		createOptions: &createOptions{},
		startOptions:  &startOptions{},
		helm:          &helmOptions{},
		newClient: func(services []string, projectOptions *compose_cmd.ProjectOptions) (composeClient, error) {
			return compose.NewClient(services, projectOptions)
		},
	}
}

func NewInstallCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return newInstallCmd(ctx, newInstallOptions(globalOptions))
}

func newInstallCmd(ctx context.Context, opts *installOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install REPO_NAME [SERVICE...]",
		Short: "Install a chart",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.helm.checkIngress(cmd.Flags()); err != nil {
				return err
			}
			chartArgs, services := splitInstallArgs(opts.Dir, args)
			opts.services = services
			return deploy(ctx, cmd, opts, chartArgs, nil)
		},
	}
	flags := cmd.Flags()
	addChartFlags(flags, opts.ChartOptions)
	flags.Lookup("dir").Usage = "local chart directory, equivalent to passing the path as REPO_NAME. All positional arguments are then SERVICE names"
	addHelmFlags(flags, opts.helm)
	addDeploymentFlags(cmd, opts)
	return cmd
}

func addDeploymentFlags(cmd *cobra.Command, opts *installOptions) {
	addValueFlags(cmd.Flags(), &opts.values)
	addContainerFlags(cmd, opts)
}

func addContainerFlags(cmd *cobra.Command, opts *installOptions) {
	cmd.PreRunE = compose_cmd.AdaptCmd(func(ctx context.Context, cmd *cobra.Command, args []string) error {
		opts.timeChanged = cmd.Flags().Changed("timeout")
		return validateFlags(opts)
	})
	flags := cmd.Flags()
	addCreateFlags(flags, opts.createOptions)
	addStartFlags(flags, opts.startOptions)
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
	if opts.noStart && opts.rollbackOnFailure {
		return fmt.Errorf("--no-start and --rollback-on-failure cannot be used together")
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

func (c *createOptions) adjustProject(project *types.Project, identities map[string]release.ServiceIdentity) error {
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
	c.scalePods(project, identities)
	return nil
}

// scalePods expects the values of --scale to be applied already.
func (c *createOptions) scalePods(project *types.Project, identities map[string]release.ServiceIdentity) {
	type podKey struct {
		workload string
		ordinal  int
	}
	podOf := func(id release.ServiceIdentity) podKey {
		if id.Ordinal == nil {
			return podKey{id.Workload, -1}
		}
		return podKey{id.Workload, *id.Ordinal}
	}
	scales, named := map[podKey]int{}, map[podKey]bool{}
	for name, id := range identities {
		service, ok := project.Services[name]
		if !ok {
			// Regular containers outside the service selection may still run and need the shared sidecars.
			service, ok = project.DisabledServices[name]
		}
		// The scheduler script of a CronJob starts the init containers itself.
		if !ok || id.Init || strings.Contains(id.Workload, "/CronJob/") {
			continue
		}
		pod := podOf(id)
		scales[pod] = max(scales[pod], service.GetScale())
		if _, ok := c.replicas[name]; ok {
			named[pod] = true
		}
	}
	for name, id := range identities {
		service, ok := project.Services[name]
		pod := podOf(id)
		if _, explicit := c.replicas[name]; !ok || !id.Init || explicit || !named[pod] {
			continue
		}
		scale := scales[pod]
		// Among init containers, the converter gives only native sidecars this policy.
		if service.Restart != types.RestartPolicyAlways && scale > 0 {
			if service.GetScale() > 0 {
				continue
			}
			scale = 1
		}
		service.SetScale(scale)
		project.Services[name] = service
	}
}

func renderedConfigPaths(renderEngine engine.RenderEngine, files map[string]string) ([]string, error) {
	paths := renderEngine.GetConfigPaths(files)
	if len(paths) == 0 {
		return nil, errors.New("chart rendered no non-empty Compose files (.yaml or .yml)")
	}
	return paths, nil
}

func deploy(ctx context.Context, cmd *cobra.Command, opts *installOptions, chartArgs []string, previous *release.Release) error {
	now := time.Now()
	tempDir, err := filepath.Abs(opts.GetTempDir())
	if err != nil {
		return err
	}
	history, err := release.LoadHistory(tempDir)
	if err != nil {
		return errors.Wrap(err, "Read release history error")
	}
	operation, current := release.OperationUpgrade, previous
	var revision int
	if previous == nil {
		operation = release.OperationInstall
		// install also replaces a record that cannot be read.
		current, _ = release.Read(tempDir)
		revision = history.NextInstallRevision(current)
	} else {
		revision = history.NextRevision(previous)
	}

	opts.helm.outputDir = opts.GetTempDir()
	project, err := renderProject(ctx, cmd, opts, chartArgs, previous)
	if err != nil {
		return err
	}

	if previous != nil {
		noticeMissingHistory(cmd.ErrOrStderr(), history, previous)
	} else if opts.services, err = withoutIngressService(opts.services, project.ingressService); err != nil {
		return err
	}
	entry := &release.HistoryEntry{
		Operation:         operation,
		TempDir:           tempDir,
		Release:           *opts.newRelease(project.chart, project.values, previous, revision, now),
		ComposeFiles:      project.composeFiles,
		Files:             project.files,
		ServiceNames:      project.serviceNames,
		ServiceIdentities: project.serviceIdentities,
		IngressService:    project.ingressService,
	}
	if operation == release.OperationInstall {
		if err := checkInstallSelection(entry, opts.services); err != nil {
			return err
		}
	}
	if _, err := startRevision(ctx, cmd, opts, history, current, entry); err != nil {
		switch {
		case !isApplyError(err):
			return err
		case opts.rollbackOnFailure:
			err = rollbackFailedUpgrade(ctx, cmd, opts, current, entry, err)
		default:
			err = withRollbackHint(err, opts.GetProjectName(), tempDir, current)
		}
		return withStartedJobsNotice(err)
	}
	if project.notes != "" {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), project.notes)
	}
	return err
}

// renderProject resolves and renders the chart without writing to the project directory, except that
// checking opts.helm.outputDir for symlink support briefly creates a directory there.
func renderProject(ctx context.Context, cmd *cobra.Command, opts *installOptions, chartArgs []string, previous *release.Release) (*renderedProject, error) {
	chart, err := resolveChart(ctx, opts.GlobalOptions, opts.ChartOptions, opts.helm, chartArgs, cmd.UseLine(), "Repo checkout failed")
	if err != nil {
		return nil, err
	}
	location, err := releaseChart(chart, opts)
	if err != nil {
		return nil, err
	}
	chart.values, err = opts.userValues(chart.chartType, previous)
	if err != nil {
		return nil, hintIfForced(chart, err)
	}
	var project *renderedProject
	if chart.chartType == helmchart.TypeHelm {
		project, err = prepareHelm(cmd, chart, opts)
	} else {
		project, err = prepareTeaChart(chart, opts)
	}
	if err != nil {
		return nil, err
	}
	location.Name = chart.metadata.Name
	location.ChartVersion = chart.metadata.Version
	location.AppVersion = chart.metadata.AppVersion
	project.chart, project.values = location, chart.values
	return project, nil
}

type composeClient interface {
	Up(ctx context.Context, opts compose.UpOptions) error
	CheckUp(ctx context.Context, configPaths []string, opts compose.UpOptions) error
	RunJob(ctx context.Context, opts compose.JobOptions) (started bool, err error)
	ContainerServices(ctx context.Context, includeOneOff bool) ([]string, error)
}

func publicRepoURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("invalid chart repository URL")
	}
	u.User = nil
	return u.String(), nil
}

func releaseChart(chart *resolvedChart, opts *installOptions) (release.Chart, error) {
	repoURL, err := publicRepoURL(chart.source.RepoURL)
	if err != nil {
		return release.Chart{}, err
	}
	c := release.Chart{
		Ref:          chart.source.Ref,
		Dir:          opts.Dir != "",
		Source:       chart.kind.String(),
		RepoURL:      repoURL,
		ChartType:    opts.helm.chartType,
		DetectedType: string(chart.chartType),
		Version:      opts.Version,
		Commit:       opts.Commit,
	}
	switch chart.kind {
	case helmchart.SourceLocal:
		c.Ref, err = filepath.Abs(c.Ref)
	case helmchart.SourceGit:
		c.ResolvedCommit, err = repo.NewClient(chart.repoPath, repo.NewClientOptions{}).HeadCommit()
	}
	return c, err
}

func (opts *installOptions) userValues(kind helmchart.ChartType, previous *release.Release) (map[string]interface{}, error) {
	providers := getter.Providers{}
	if kind == helmchart.TypeHelm {
		providers = getter.All(cli.New())
	}
	current, err := opts.values.MergeValues(providers)
	if err != nil {
		if kind == helmchart.TypeTeaChart {
			err = errors.Wrap(err, "Render chart error")
		}
		return nil, err
	}
	if previous != nil && !opts.resetValues {
		return release.MergeValues(previous.Values, current), nil
	}
	return current, nil
}

func (opts *installOptions) newRelease(chart release.Chart, userValues map[string]interface{}, previous *release.Release, revision int, now time.Time) *release.Release {
	r := &release.Release{
		SchemaVersion: release.SchemaVersion,
		Project:       opts.GetProjectName(),
		Revision:      revision,
		InstalledAt:   now,
		UpdatedAt:     now,
		Chart:         chart,
		Helm: release.Helm{
			Namespace:   opts.helm.namespace,
			KubeVersion: opts.helm.kubeVersion,
			PublishAll:  opts.helm.publishAll,
			Strict:      opts.helm.strict,
			Ingress:     opts.helm.ingress,
		},
		Services: opts.services,
		Values:   userValues,
	}
	if previous != nil {
		r.InstalledAt = previous.InstalledAt
		r.Services = previous.Services
		r.Helm.IngressHTTPPort = previous.Helm.IngressHTTPPort
		r.Helm.IngressHTTPSPort = previous.Helm.IngressHTTPSPort
	}
	if opts.helm.ingress {
		r.Helm.IngressHTTPPort = opts.helm.ingressHTTPPort
		r.Helm.IngressHTTPSPort = opts.helm.ingressHTTPSPort
	}
	if chart.DetectedType == string(helmchart.TypeHelm) {
		r.VolumeOwners = opts.volumeOwners
		r.SubPathVolumes = opts.subPathVolumes
		r.ServiceIdentities = selectedIdentities(r.Services, previous, opts.serviceIdentities)
	}
	return r
}

type renderedProject struct {
	chart             release.Chart
	values            map[string]interface{}
	files             []release.File
	composeFiles      []string
	serviceNames      []string
	serviceIdentities map[string]release.ServiceIdentity
	ingressService    string
	secretEnv         map[string][]string
	notes             string
}

func prepareTeaChart(chart *resolvedChart, opts *installOptions) (*renderedProject, error) {
	tea := opts.GetTeaChart()
	renderEngine, err := chart.teaChartEngine(tea, false)
	if err != nil {
		return nil, err
	}
	chart.metadata = tea.Metadata
	rendered, err := renderEngine.RenderValues(chart.values, false)
	if err != nil {
		return nil, hintIfForced(chart, errors.Wrap(err, "Render chart error"))
	}
	files, err := renderEngine.Outputs(rendered)
	if err != nil {
		return nil, hintIfForced(chart, errors.Wrap(err, "Render chart error"))
	}
	if chart.forced {
		if err := checkTeachartOutput(rendered); err != nil {
			return nil, err
		}
	}
	paths, err := renderedConfigPaths(renderEngine, rendered)
	if err != nil {
		return nil, err
	}
	composeFiles := make([]string, 0, len(paths))
	for _, name := range paths {
		rel, err := filepath.Rel(tea.TempDir, name)
		if err != nil {
			return nil, err
		}
		composeFiles = append(composeFiles, filepath.ToSlash(rel))
	}
	return &renderedProject{
		files:        files,
		composeFiles: composeFiles,
		notes:        rendered[path.Join(tea.Name, "templates", app.DefaultNotesFileName)],
	}, nil
}

func prepareHelm(cmd *cobra.Command, chart *resolvedChart, opts *installOptions) (*renderedProject, error) {
	rendered, result, err := convertHelmChart(chart, opts.GlobalOptions, opts.helm, opts.values)
	if err != nil {
		return nil, err
	}
	printWarnings(cmd.ErrOrStderr(), result)
	names := result.Project.ServiceNames()
	identities := make(map[string]release.ServiceIdentity, len(result.ServiceIdentities))
	for name, id := range result.ServiceIdentities {
		identities[name] = release.ServiceIdentity(id)
	}
	if opts.recordedSelection != nil {
		opts.services, err = reconcileServices(cmd.ErrOrStderr(), opts.recordedSelection, names, identities)
		if err != nil {
			return nil, err
		}
	}
	opts.volumeOwners = result.VolumeOwners
	opts.subPathVolumes = result.SubPathVolumes
	opts.serviceIdentities = identities

	output, err := result.OutputFiles()
	if err != nil {
		return nil, err
	}
	files := make([]release.File, 0, len(output))
	for _, file := range output {
		files = append(files, release.File(file))
	}
	return &renderedProject{
		files:             files,
		composeFiles:      []string{convert.ComposeFileName},
		serviceNames:      names,
		serviceIdentities: identities,
		ingressService:    result.IngressService,
		secretEnv:         result.SecretEnv,
		notes:             rendered.Notes,
	}, nil
}

// composeUp returns the deployed services, which include the dependencies of selected ones, but never
// those in disabled.
func composeUp(ctx context.Context, client composeClient, opts *installOptions, entry *release.HistoryEntry, disabled []string) ([]string, error) {
	var services []string
	if err := client.Up(ctx, newUpOptions(opts, entry, disabled, &services)); err != nil {
		return nil, wrapUpError(err)
	}
	return services, nil
}

func wrapUpError(err error) error {
	return errors.Wrap(err, "Execute docker compose up error")
}

// newUpOptions sets services once Compose has loaded the project.
func newUpOptions(opts *installOptions, entry *release.HistoryEntry, disabled []string, services *[]string) compose.UpOptions {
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
	adjust := *opts.createOptions
	adjust.replicas = maps.Clone(opts.replicas)
	maps.DeleteFunc(adjust.replicas, func(name string, _ int) bool { return slices.Contains(disabled, name) })
	return compose.UpOptions{
		Create:   create,
		Start:    start,
		NoStart:  opts.noStart,
		Disabled: disabled,
		AdjustProject: func(project *types.Project) error {
			*services = project.ServiceNames()
			compose.AddTeachartLabels(project, entry.Release.Chart.Name, entry.Release.Chart.ChartVersion)
			return adjust.adjustProject(project, entry.ServiceIdentities)
		},
	}
}
