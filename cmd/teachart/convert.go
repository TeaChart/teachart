// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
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
		ChartOptions:  options.NewChartOptions(),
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
	if err := opts.helm.checkIngress(cmd.Flags()); err != nil {
		return err
	}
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
	if err := result.Prune(target, release.FileName, release.HistoryDirName); err != nil {
		return errors.Wrap(err, "Remove stale files error")
	}
	noticeZeroReplicas(cmd.ErrOrStderr(), result)
	noticeUpgradeJobs(cmd.ErrOrStderr(), result.UpgradeJobs)

	_, err = fmt.Fprintln(cmd.OutOrStdout(), outputDir)
	return err
}

// noticeZeroReplicas is needed because Compose silently skips dependencies that are left at scale 0.
func noticeZeroReplicas(w io.Writer, result *convert.Result) {
	mains, inits := map[string][]string{}, map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(result.ServiceIdentities)) {
		svc, id := result.Project.Services[name], result.ServiceIdentities[name]
		switch {
		case svc.GetScale() != 0:
		case id.Init:
			inits[id.Workload] = append(inits[id.Workload], name)
		default:
			mains[id.Workload] = append(mains[id.Workload], name)
		}
	}
	for _, workload := range slices.Sorted(maps.Keys(inits)) {
		var command strings.Builder
		command.WriteString("docker compose up -d")
		for _, name := range slices.Concat(mains[workload], inits[workload]) {
			command.WriteString(" --scale " + name + "=1")
		}
		_, kindAndName, _ := strings.Cut(workload, "/")
		_, _ = fmt.Fprintf(w, "NOTICE: %s has 0 replicas. To start it, run `%s` in the output directory. Compose skips the services you leave out\n",
			strings.Replace(kindAndName, "/", " ", 1), command.String())
	}
}

func noticeUpgradeJobs(w io.Writer, jobs []convert.UpgradeJob) {
	var before, after, automatic []string
	for _, job := range jobs {
		_, name, _ := strings.Cut(job.Job, "/")
		if job.Install {
			automatic = append(automatic, name)
			continue
		}
		if slices.Contains(job.Types, convert.HookPreUpgrade) {
			before = append(before, upgradeJobCommand(job))
		}
		if slices.Contains(job.Types, convert.HookPostUpgrade) {
			after = append(after, upgradeJobCommand(job))
		}
	}
	if len(before)+len(after) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w, "NOTICE: `docker compose up` does not run the Jobs that are only for upgrades. To upgrade a running project, run these commands in the output directory in this order, and stop if one fails:")
	for _, command := range slices.Concat(before, []string{"docker compose up -d"}, after) {
		_, _ = fmt.Fprintln(w, "  "+command)
	}
	if len(automatic) > 0 {
		_, _ = fmt.Fprintf(w, "These Jobs are for installs and upgrades. `docker compose up -d` runs them, so they need no command of their own: %s\n", strings.Join(automatic, ", "))
	}
}

func upgradeJobCommand(job convert.UpgradeJob) string {
	if len(job.Services) == 1 {
		return "docker compose run --rm " + job.Services[0]
	}
	// "run" starts only one service, but the containers of a pod run together.
	return "docker compose up --abort-on-container-failure " + strings.Join(job.Services, " ")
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
	if err := refuseToRemove(outputDir, target, chartPath); err != nil {
		return "", fmt.Errorf("refusing to remove %s: %w", outputDir, err)
	}
	return target, nil
}

func refuseToRemove(outputDir, target, chartPath string) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	var identities []identity
	for _, protected := range []string{workingDir, chartPath} {
		names, err := absoluteNames(protected)
		if err != nil {
			return fmt.Errorf("cannot identify %s: %w", protected, err)
		}
		for _, name := range names {
			for _, dir := range []string{outputDir, target} {
				if rel, err := filepath.Rel(dir, name); err == nil && !isOutsideOf(rel) {
					return fmt.Errorf("it contains %s", protected)
				}
			}
			infos, err := pathIdentities(name)
			if err != nil {
				return fmt.Errorf("cannot identify %s: %w", protected, err)
			}
			for _, info := range infos {
				identities = append(identities, identity{info, protected})
			}
		}
	}
	protected, err := findProtected(target, identities)
	if err != nil {
		return fmt.Errorf("cannot check its content: %w", err)
	}
	if protected != "" {
		return fmt.Errorf("it contains %s", protected)
	}
	return nil
}

// identity belongs to a protected path or one of its ancestors.
type identity struct {
	info      os.FileInfo
	protected string
}

// absoluteNames returns name with and without links resolved, or nothing if it does not exist.
func absoluteNames(name string) ([]string, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	resolved, err := resolvePath(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return []string{name, resolved}, err
}

// pathIdentities returns the identities of name and its ancestors. Ancestors that deny access are left
// out: they cannot be the output directory, which has been listed.
func pathIdentities(name string) ([]os.FileInfo, error) {
	var infos []os.FileInfo
	for dir := name; ; dir = filepath.Dir(dir) {
		info, err := statIdentity(dir)
		switch {
		case err == nil:
			infos = append(infos, info)
		case dir == name || !errors.Is(err, fs.ErrPermission):
			return nil, err
		}
		if dir == filepath.Dir(dir) {
			return infos, nil
		}
	}
}

// findProtected compares identities, because mounts and shares give a directory several names.
func findProtected(root string, identities []identity) (string, error) {
	found := ""
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		info, err := statIdentity(name)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(identities, func(id identity) bool { return os.SameFile(info, id.info) }); i >= 0 {
			found = identities[i].protected
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

func statIdentity(name string) (os.FileInfo, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if os.SameFile(info, info) {
		return info, nil
	}
	// On Windows, SameFile hides why the file ID cannot be read.
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	_ = file.Close()
	return nil, fmt.Errorf("%s has no file ID", name)
}

func isOutsideOf(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
