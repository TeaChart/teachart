// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/engine/helm"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
)

type startedRevision struct {
	client   composeClient
	services []string
	entry    *release.HistoryEntry
}

// applyError means that files or containers may have changed, unlike earlier errors of startRevision.
type applyError struct{ error }

func (e *applyError) Unwrap() error { return e.error }

func isApplyError(err error) bool {
	var target *applyError
	return errors.As(err, &target)
}

// startRevision returns an applyError if applying entry failed. current is the record that entry
// replaces, or nil.
func startRevision(ctx context.Context, cmd *cobra.Command, opts *installOptions, history *release.History, current *release.Release, entry *release.HistoryEntry) (*startedRevision, error) {
	tempDir := opts.GetTempDir()
	projectOptions := opts.GetProjectOptions()
	if isHelmRelease(&entry.Release) {
		// compose resolves the relative ./files/... paths against the project directory
		projectOptions.ProjectDir = tempDir
	}
	for _, name := range entry.ComposeFiles {
		projectOptions.ConfigPaths = append(projectOptions.ConfigPaths, filepath.Join(tempDir, filepath.FromSlash(name)))
	}
	stderr := cmd.ErrOrStderr()
	hooks, err := planHooks(stderr, opts, entry)
	if err != nil {
		return nil, err
	}
	client, err := opts.newClient(withIngressService(hooks.selected, entry.IngressService), projectOptions)
	if err != nil {
		return nil, errors.Wrap(err, "Create compose client error")
	}

	// Once another record replaces it, only the stored status tells that this entry succeeded.
	if e := history.Current(current); e != nil && e.Status != release.StatusDeployed {
		e.Status = release.StatusDeployed
		if err := release.WriteHistory(tempDir, e); err != nil {
			return nil, errors.Wrap(err, "Write release history error")
		}
	}
	entry.Status = release.StatusPending
	if err := release.WriteHistory(tempDir, entry); err != nil {
		return nil, errors.Wrap(err, "Write release history error")
	}

	services, err := applyRevision(ctx, stderr, client, opts, entry, hooks)
	latest := current
	entry.Status = release.StatusFailed
	if err == nil {
		latest = &entry.Release
		entry.Status = release.StatusDeployed
	}
	if historyErr := release.WriteHistory(tempDir, entry); historyErr != nil {
		_, _ = fmt.Fprintf(stderr, "WARNING: revision %d is not marked as %s in the history: %s\n", entry.Release.Revision, entry.Status, historyErr)
	}
	if err == nil {
		if pruneErr := opts.pruneOutput(ctx, client, entry, hooks.idleSidecars); pruneErr != nil {
			_, _ = fmt.Fprintf(stderr, "WARNING: stale files remain in %s: %s\n", tempDir, pruneErr)
		}
	}
	if historyErr := release.PruneHistory(tempDir, latest); historyErr != nil {
		_, _ = fmt.Fprintf(stderr, "WARNING: old revisions remain in %s: %s\n", release.HistoryPath(tempDir), historyErr)
	}
	if err != nil {
		return nil, &applyError{err}
	}
	return &startedRevision{client: client, services: services, entry: entry}, nil
}

// applyRevision returns the services that may have containers now.
func applyRevision(ctx context.Context, stderr io.Writer, client composeClient, opts *installOptions, entry *release.HistoryEntry, hooks *hookPlan) (services []string, err error) {
	tempDir := opts.GetTempDir()
	if err := writeGenerated(tempDir, entry); err != nil {
		return nil, errors.Wrap(err, "Write compose project error")
	}
	jobsStarted := false
	defer func() {
		if err != nil && jobsStarted {
			err = &startedJobsError{err}
		}
	}()
	jobsStarted, err = runHookJobs(ctx, stderr, client, opts, entry, hookPreUpgrade, hooks.before)
	if err != nil {
		return nil, err
	}
	if !hooks.skipUp {
		services, err = composeUp(ctx, client, opts, entry.Release.Chart, entry.ServiceIdentities, hooks.disabled)
		if err != nil {
			return nil, err
		}
	}
	afterStarted, err := runHookJobs(ctx, stderr, client, opts, entry, hookPostUpgrade, hooks.after)
	jobsStarted = jobsStarted || afterStarted
	if err != nil {
		return nil, err
	}
	return append(services, hooks.disabled...), errors.Wrap(release.Write(tempDir, &entry.Release), "Write release record error")
}

func isHelmRelease(r *release.Release) bool {
	return r.Chart.DetectedType == string(helmchart.TypeHelm)
}

func writeGenerated(tempDir string, entry *release.HistoryEntry) error {
	if isHelmRelease(&entry.Release) {
		return convert.WriteFiles(tempDir, convertFiles(entry.Files))
	}
	return helm.WriteFiles(tempDir, entry.Files)
}

func convertFiles(files []release.File) []convert.File {
	converted := make([]convert.File, 0, len(files))
	for _, file := range files {
		converted = append(converted, convert.File(file))
	}
	return converted
}

// pruneOutput removes files of earlier releases unless a container that may still mount them was not
// subject to recreation. The next full deployment removes what is left. Containers of finished Jobs do
// not read the files again, but those of idleSidecars may still run.
func (opts *installOptions) pruneOutput(ctx context.Context, client composeClient, entry *release.HistoryEntry, idleSidecars []string) error {
	if !isHelmRelease(&entry.Release) || opts.noRecreate || opts.noStart || len(opts.services) > 0 {
		return nil
	}
	recreated, err := client.ContainerServices(ctx, false)
	if err != nil {
		return err
	}
	all, err := client.ContainerServices(ctx, true)
	if err != nil {
		return err
	}
	keepsFiles := func(service string) bool {
		return !slices.Contains(entry.ServiceNames, service) || slices.Contains(idleSidecars, service)
	}
	if len(all) != len(recreated) || slices.ContainsFunc(all, keepsFiles) {
		return nil
	}
	return convert.PruneFiles(opts.GetTempDir(), convertFiles(entry.Files), release.FileName, release.HistoryDirName)
}

func withRollbackHint(err error, projectName, tempDir string, current *release.Release) error {
	if current == nil {
		return err
	}
	var target *release.HistoryEntry
	history, reason := release.LoadHistory(tempDir)
	if reason == nil {
		target, reason = history.DefaultTarget(current)
	}
	if reason == nil {
		reason = checkRollback(projectName, tempDir, target)
	}
	upgrade := upgradeCommand(projectName, current.Project)
	switch {
	case reason == nil:
		return fmt.Errorf("%w\nrun `teachart rollback` to return to revision %d", err, target.Release.Revision)
	case errors.Is(reason, release.ErrNoRollbackTarget):
		return fmt.Errorf("%w\nthere is no revision to roll back to, run `%s` to redeploy the recorded revision %d", err, upgrade, current.Revision)
	case history != nil && slices.ContainsFunc(history.Entries, func(e *release.HistoryEntry) bool {
		_, targetErr := history.Target(e.Release.Revision, current)
		return targetErr == nil && checkRollback(projectName, tempDir, e) == nil
	}):
		return fmt.Errorf("%w\ncannot select a revision to roll back to: %v, run `teachart history` to list the revisions and `teachart rollback REVISION` to return to one", err, reason)
	case errors.Is(reason, errWrongProject):
		return fmt.Errorf("%w\ncannot roll back: %v", err, reason)
	case errors.Is(reason, errNoSuchService):
		// Without names, upgrade would look for the same missing service.
		return fmt.Errorf("%w\ncannot roll back: %v, run `%s SERVICE...` with services of the recorded revision %d to redeploy them", err, reason, upgrade, current.Revision)
	default:
		return fmt.Errorf("%w\ncannot roll back: %v, run `%s` to redeploy the recorded revision %d", err, reason, upgrade, current.Revision)
	}
}

func noticeMissingHistory(w io.Writer, history *release.History, current *release.Release) {
	if history.Current(current) != nil {
		return
	}
	reason := "has no history"
	if err := unreadableError(history, current.Revision); err != nil {
		reason = fmt.Sprintf("has a history entry that cannot be read (%s)", err)
	}
	_, _ = fmt.Fprintf(w, "NOTICE: revision %d %s, so `teachart rollback` cannot return to it\n", current.Revision, reason)
}

func unreadableError(history *release.History, revision int) error {
	i := slices.IndexFunc(history.Unreadable, func(u release.UnreadableEntry) bool { return u.Revision == revision })
	if i < 0 {
		return nil
	}
	return history.Unreadable[i].Err
}
