// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

var errWrongProject = errors.New("wrong project name")

func NewRollbackCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return newRollbackCmd(ctx, newInstallOptions(globalOptions))
}

func newRollbackCmd(ctx context.Context, opts *installOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollback [REVISION]",
		Short: "Return to an earlier successful revision",
		Long: `Restore the generated files of an earlier successful revision and start its
services. The chart is not needed, and the result is saved as a new revision.

Without REVISION, return to the last deployed revision if the latest install or
upgrade failed, retry the target if the latest rollback failed, and otherwise
return to the previous successful revision.

Data in volumes is not restored.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			revision := 0
			if len(args) > 0 {
				var err error
				if revision, err = parseRevision(args[0]); err != nil {
					return err
				}
			}
			return rollback(ctx, cmd, opts, revision)
		},
	}
	opts.removeOrphans = true
	addContainerFlags(cmd, opts)
	return cmd
}

func parseRevision(arg string) (int, error) {
	revision, err := strconv.Atoi(arg)
	if err != nil || revision < 1 || strconv.Itoa(revision) != arg {
		return 0, fmt.Errorf("invalid revision %q: expected a positive integer, run `teachart history` to list the revisions", arg)
	}
	return revision, nil
}

// rollback deploys the default target if revision is 0.
func rollback(ctx context.Context, cmd *cobra.Command, opts *installOptions, revision int) error {
	now := time.Now()
	tempDir, err := filepath.Abs(opts.GetTempDir())
	if err != nil {
		return err
	}
	current, history, err := readHistory(tempDir)
	if err != nil {
		return err
	}
	target, err := rollbackTarget(history, current, revision)
	if err != nil {
		return err
	}
	if err := checkRollback(opts.GetProjectName(), tempDir, target); err != nil {
		return fmt.Errorf("cannot roll back: %w", err)
	}
	opts.services = target.Release.Services
	if isHelmRelease(&target.Release) {
		opts.services, err = reconcileServices(cmd.ErrOrStderr(), &target.Release, target.ServiceNames, target.ServiceIdentities)
		if err != nil {
			return err
		}
	}

	entry := *target
	entry.Operation = release.OperationRollback
	entry.Target = target.Release.Revision
	entry.TempDir = tempDir
	entry.Release.Revision = history.NextRevision(current)
	entry.Release.InstalledAt = current.InstalledAt
	entry.Release.UpdatedAt = now
	if isHelmRelease(&target.Release) {
		entry.Release.VolumeOwners = mergeVolumeOwners(target.Release.VolumeOwners, current.VolumeOwners)
		entry.Release.SubPathVolumes = mergeSubPathVolumes(&target.Release, current, entry.Release.VolumeOwners)
	}
	started, err := startRevision(ctx, cmd, opts, history, current, &entry)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Rolled back to revision %d as revision %d. Data in volumes was not restored.\n", entry.Target, entry.Release.Revision); err != nil {
		return err
	}
	if len(opts.services) > 0 {
		reportOtherServices(ctx, cmd, started, entry.Target)
	}
	return nil
}

func rollbackTarget(history *release.History, current *release.Release, revision int) (*release.HistoryEntry, error) {
	if current == nil {
		return nil, release.ErrNoRollbackTarget
	}
	var target *release.HistoryEntry
	var err error
	if revision == 0 {
		target, err = history.DefaultTarget(current)
	} else {
		target, err = history.Target(revision, current)
	}
	if err != nil && !errors.Is(err, release.ErrNoRollbackTarget) {
		err = fmt.Errorf("%w, run `teachart history` to list the revisions", err)
	}
	return target, err
}

// checkRollback checks the project name last, so that errWrongProject means that -p is all it takes.
func checkRollback(projectName, tempDir string, target *release.HistoryEntry) error {
	r := &target.Release
	if !isHelmRelease(r) && !sameDir(tempDir, target.TempDir) {
		return fmt.Errorf("revision %d was deployed in %s, not %s, and its generated files may contain the old absolute path", r.Revision, target.TempDir, tempDir)
	}
	if isHelmRelease(r) {
		if _, err := matchServices(r, target.ServiceNames, target.ServiceIdentities); err != nil {
			return fmt.Errorf("revision %d lacks a service of the recorded selection: %w", r.Revision, err)
		}
	}
	if projectName != r.Project {
		return fmt.Errorf("%w: revision %d belongs to project %q, not %q, pass -p %s to roll back", errWrongProject, r.Revision, r.Project, projectName, r.Project)
	}
	return nil
}

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// mergeVolumeOwners keeps the names of volumes created after the target, so that a later upgrade finds them.
func mergeVolumeOwners(target, current map[string]string) map[string]string {
	merged := make(map[string]string, len(target)+len(current))
	owned := make(map[string]bool, len(target))
	for name, owner := range target {
		merged[name] = owner
		owned[owner] = true
	}
	for _, name := range slices.Sorted(maps.Keys(current)) {
		if _, taken := merged[name]; !taken && !owned[current[name]] {
			merged[name] = current[name]
		}
	}
	return merged
}

// mergeSubPathVolumes merges the subPaths of the volumes that both releases mount by subPath, and adds
// the volumes that mergeVolumeOwners adds. Other volumes of the target stay whole, because its files
// mount them that way.
func mergeSubPathVolumes(target, current *release.Release, owners map[string]string) map[string][]string {
	merged := maps.Clone(target.SubPathVolumes)
	if merged == nil {
		merged = map[string][]string{}
	}
	for name, subPaths := range current.SubPathVolumes {
		_, inTarget := target.VolumeOwners[name]
		if owners[name] != current.VolumeOwners[name] || inTarget && len(merged[name]) == 0 {
			continue
		}
		union := slices.Concat(merged[name], subPaths)
		slices.Sort(union)
		merged[name] = slices.Compact(union)
	}
	return merged
}

func reportOtherServices(ctx context.Context, cmd *cobra.Command, started *startedRevision, target int) {
	stderr := cmd.ErrOrStderr()
	services, err := started.client.ContainerServices(ctx, false)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "WARNING: cannot check for services outside revision %d: %s\n", target, err)
		return
	}
	others := slices.DeleteFunc(slices.Clone(services), func(name string) bool { return slices.Contains(started.services, name) })
	if len(others) == 0 {
		return
	}
	slices.Sort(others)
	others = slices.Compact(others)
	_, _ = fmt.Fprintf(stderr, "NOTICE: these services have containers but are not in the service selection of revision %d: %s. Run `teachart uninstall %s` to remove them\n",
		target, strings.Join(others, ", "), strings.Join(others, " "))
}
