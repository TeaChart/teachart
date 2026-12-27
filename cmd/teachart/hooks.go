// Copyright © 2026 TeaChart Authors

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/xkube"
	"gopkg.in/yaml.v3"
)

const (
	hookPreInstall  = "pre-install"
	hookPostInstall = "post-install"
	hookPreUpgrade  = "pre-upgrade"
	hookPostUpgrade = "post-upgrade"
)

// hookJob is a Job of a Helm chart that belongs to an install or upgrade hook.
type hookJob struct {
	xkube.Hook
	services []string
	main     []string
	sidecars []string
	// shared are helpers that services outside the Job may use too.
	shared []string
}

func (j *hookJob) runsOn(hooks ...string) bool {
	return slices.ContainsFunc(hooks, func(hook string) bool { return slices.Contains(j.Types, hook) })
}

func (j *hookJob) selected(services []string) bool {
	return len(services) == 0 || slices.ContainsFunc(j.services, func(name string) bool { return slices.Contains(services, name) })
}

type composeModel struct {
	Services map[string]map[string]any `yaml:"services"`
}

func (m *composeModel) dependencies(name string) map[string]any {
	dependencies, _ := m.Services[name]["depends_on"].(map[string]any)
	return dependencies
}

func (m *composeModel) extension(name string) map[string]any {
	extension, _ := m.Services[name][xkube.Key].(map[string]any)
	return extension
}

// loadHookJobs returns the Jobs in the order in which Helm runs them within one hook.
func loadHookJobs(entry *release.HistoryEntry) ([]*hookJob, error) {
	if !isHelmRelease(&entry.Release) {
		return nil, nil
	}
	var model composeModel
	for _, file := range entry.Files {
		if slices.Contains(entry.ComposeFiles, file.Path) {
			if err := yaml.Unmarshal(file.Content, &model); err != nil {
				return nil, fmt.Errorf("read hook Jobs from %s: %w", file.Path, err)
			}
		}
	}
	jobs := map[string]*hookJob{}
	for _, name := range slices.Sorted(maps.Keys(model.Services)) {
		mark, ok := model.extension(name)["hook"]
		if !ok {
			continue
		}
		workload, err := xkube.DecodeService(name, map[string]any{xkube.Key: map[string]any{"hook": mark}})
		if err != nil {
			return nil, err
		}
		// Jobs with different hooks can have the same name.
		key := workload.Hook.Job + " " + strings.Join(workload.Hook.Types, ",")
		job := jobs[key]
		if job == nil {
			job = &hookJob{Hook: *workload.Hook}
			jobs[key] = job
		}
		job.services = append(job.services, name)
	}
	if len(jobs) == 0 {
		jobs = legacyHookJobs(&model, entry.ServiceIdentities)
	}
	for _, job := range jobs {
		for _, name := range job.services {
			if id, ok := entry.ServiceIdentities[name]; ok && !id.Init {
				job.main = append(job.main, name)
			}
			container, _ := model.extension(name)["container"].(map[string]any)
			if container["sidecar"] == true {
				job.sidecars = append(job.sidecars, name)
			}
			for dependency := range model.dependencies(name) {
				_, identified := entry.ServiceIdentities[dependency]
				if !identified && !slices.Contains(job.services, dependency) && model.extension(dependency)["composeOnly"] == true {
					job.shared = append(job.shared, dependency)
				}
			}
		}
		slices.Sort(job.shared)
		job.shared = slices.Compact(job.shared)
	}
	return slices.SortedFunc(maps.Values(jobs), func(a, b *hookJob) int {
		return cmp.Or(cmp.Compare(a.Weight, b.Weight), convert.CompareJobs(a.Job, b.Job), slices.Compare(a.services, b.services))
	}), nil
}

// legacyHookJobs finds pre-install Jobs in files without hook marks. Earlier versions of teachart made
// services of other workloads wait only for those Jobs to complete.
func legacyHookJobs(model *composeModel, identities map[string]release.ServiceIdentity) map[string]*hookJob {
	jobs := map[string]*hookJob{}
	dependents := map[string][]string{}
	for name := range model.Services {
		for dependency, raw := range model.dependencies(name) {
			dependents[dependency] = append(dependents[dependency], name)
			config, _ := raw.(map[string]any)
			waiting, awaited := identities[name], identities[dependency]
			if config["condition"] == types.ServiceConditionCompletedSuccessfully && waiting.Workload != "" &&
				waiting.Workload != awaited.Workload && strings.Contains(awaited.Workload, "/Job/") {
				jobs[awaited.Workload] = &hookJob{Hook: xkube.Hook{Job: awaited.Workload, Types: []string{hookPreInstall}}}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(model.Services)) {
		workload := identities[name].Workload
		if workload == "" && len(dependents[name]) > 0 {
			// A helper belongs to the Job if nothing else depends on it.
			workload = identities[dependents[name][0]].Workload
			if slices.ContainsFunc(dependents[name], func(other string) bool { return identities[other].Workload != workload }) {
				continue
			}
		}
		if job := jobs[workload]; job != nil {
			job.services = append(job.services, name)
		}
	}
	return jobs
}

// hookPlan tells how one operation treats the hook Jobs of a revision.
type hookPlan struct {
	before, after []*hookJob
	// disabled are the services that must not start with the application.
	disabled []string
	// selected are the services to start with the application. Empty means all, unless skipUp is set.
	selected []string
	skipUp   bool
	// idleSidecars may still run from an earlier operation.
	idleSidecars []string
}

func planHooks(w io.Writer, opts *installOptions, entry *release.HistoryEntry) (*hookPlan, error) {
	jobs, err := loadHookJobs(entry)
	if err != nil {
		return nil, err
	}
	plan := &hookPlan{}
	var skipped, unselected []string
	for _, job := range jobs {
		if entry.Operation == release.OperationInstall && job.runsOn(hookPreInstall, hookPostInstall) {
			continue
		}
		plan.disabled = append(plan.disabled, job.services...)
		upgrades := entry.Operation == release.OperationUpgrade && job.runsOn(hookPreUpgrade, hookPostUpgrade)
		if upgrades && opts.noStart {
			skipped = append(skipped, job.Job)
		}
		runs := false
		if upgrades && !opts.noStart {
			if job.runsOn(hookPreUpgrade) {
				plan.before = append(plan.before, job)
				runs = true
			}
			if job.runsOn(hookPostUpgrade) {
				if job.selected(opts.services) {
					plan.after = append(plan.after, job)
					runs = true
				} else {
					unselected = append(unselected, job.Job)
				}
			}
		}
		if !runs {
			plan.idleSidecars = append(plan.idleSidecars, job.sidecars...)
		}
	}
	plan.selected = slices.DeleteFunc(slices.Clone(opts.services), func(name string) bool { return slices.Contains(plan.disabled, name) })
	plan.skipUp = len(opts.services) > 0 && len(plan.selected) == 0

	if len(skipped) > 0 {
		_, _ = fmt.Fprintf(w, "NOTICE: these upgrade Jobs do not run because of --no-start: %s\n", strings.Join(skipped, ", "))
	}
	if len(unselected) > 0 {
		_, _ = fmt.Fprintf(w, "NOTICE: these post-upgrade Jobs do not run because they are not in the service selection: %s\n", strings.Join(unselected, ", "))
	}
	if plan.skipUp {
		_, _ = fmt.Fprintln(w, "NOTICE: only services of hook Jobs are selected, so no other services are started")
	}
	return plan, nil
}

// checkUp finds mistakes in the service selection and --scale that Compose would report only after the
// pre-upgrade Jobs have run.
func checkUp(ctx context.Context, client composeClient, opts *installOptions, entry *release.HistoryEntry, hooks *hookPlan) error {
	if len(hooks.before)+len(hooks.after) == 0 {
		return nil
	}
	var services []string
	up := newUpOptions(opts, entry, hooks.disabled, &services)
	if hooks.skipUp {
		return wrapUpError(compose.PrepareUp(&types.Project{}, up))
	}
	dir, err := os.MkdirTemp("", "teachart-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	var paths []string
	for _, file := range entry.Files {
		if !slices.Contains(entry.ComposeFiles, file.Path) {
			continue
		}
		path := filepath.Join(dir, fmt.Sprintf("%d.yaml", len(paths)))
		if err := os.WriteFile(path, file.Content, 0o600); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	return wrapUpError(client.CheckUp(ctx, paths, up))
}

// checkInstallSelection rejects Jobs that an install never runs.
func checkInstallSelection(entry *release.HistoryEntry, services []string) error {
	jobs, err := loadHookJobs(entry)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if job.runsOn(hookPreInstall, hookPostInstall) {
			continue
		}
		for _, name := range services {
			if slices.Contains(job.services, name) {
				return fmt.Errorf("cannot install service %q: Job %s runs only on upgrade", name, job.Job)
			}
		}
	}
	return nil
}

// startedJobsError means that at least one upgrade Job started before the failure.
type startedJobsError struct{ error }

func (e *startedJobsError) Unwrap() error { return e.error }

// withStartedJobsNotice expects the complete error of the command, so that the notice comes last.
func withStartedJobsNotice(err error) error {
	var target *startedJobsError
	if !errors.As(err, &target) {
		return err
	}
	return fmt.Errorf("%w\nupgrade Jobs have already run. Their changes, such as database migrations, are not undone, and the earlier version of the application may not work with the changed data", err)
}

func runHookJobs(ctx context.Context, w io.Writer, client composeClient, opts *installOptions, entry *release.HistoryEntry, hook string, jobs []*hookJob) (started bool, err error) {
	if len(jobs) == 0 {
		return false, nil
	}
	ctx, stop := interruptible(ctx)
	defer stop()
	for _, job := range jobs {
		_, _ = fmt.Fprintf(w, "Running %s Job %s\n", hook, job.Job)
		jobStarted, err := client.RunJob(ctx, compose.JobOptions{
			Services:    job.services,
			Main:        job.main,
			Shared:      job.shared,
			Timeout:     opts.GetWaitTimeOut(),
			StopTimeout: opts.getTimeOut(),
			QuietPull:   opts.quietPull,
			AdjustProject: func(project *types.Project) error {
				compose.AddTeachartLabels(project, entry.Release.Chart.Name, entry.Release.Chart.ChartVersion)
				return opts.adjustProject(project, entry.ServiceIdentities)
			},
		})
		started = started || jobStarted
		if err != nil {
			return started, fmt.Errorf("%s Job %s failed: %w", hook, job.Job, err)
		}
	}
	return started, nil
}

// interruptible cancels the context on the first interrupt. The handler of main exits at once, which
// would leave the Job running, so it is replaced for the rest of the process.
func interruptible(ctx context.Context) (context.Context, context.CancelFunc) {
	signal.Reset(os.Interrupt, syscall.SIGTERM)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	// A second interrupt ends the process.
	context.AfterFunc(ctx, stop)
	return ctx, stop
}
