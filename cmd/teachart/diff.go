// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/diff"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

const previewHelp = `The changes are relative to the files saved for the current revision. Unlike
` + "`helm upgrade --dry-run`" + `, which prints the full output, only differences are
printed. Use ` + "`teachart template`" + ` to see the full content.

Fetching the chart may update the chart cache or repository checkout outside the
project directory.

Secrets are masked unless --show-secrets is set. Masking relies on names and
origins and cannot find every secret, so check the output before sharing it.`

func NewDiffCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return newDiffCmd(ctx, newInstallOptions(globalOptions))
}

func newDiffCmd(ctx context.Context, opts *installOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Preview how an upgrade would change the generated files",
		Long: `Print how ` + "`teachart upgrade`" + ` with the same flags would change the generated
files, without changing the project directory or containers. The output is the
same as that of ` + "`teachart upgrade --dry-run`" + `.

` + previewHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := readInstalled(opts.GetTempDir())
			if err != nil {
				return err
			}
			return previewUpgrade(ctx, cmd, opts, nil, record)
		},
	}
	addUpgradeRenderFlags(cmd.Flags(), opts)
	return cmd
}

func previewUpgrade(ctx context.Context, cmd *cobra.Command, opts *installOptions, services []string, record *release.Release) error {
	stderr := cmd.ErrOrStderr()
	baseline, err := loadBaseline(stderr, opts.GetTempDir(), record)
	if err != nil {
		return err
	}
	if err := opts.applyRelease(cmd.Flags(), services, record); err != nil {
		return err
	}
	// Without outputDir, symlink support is checked outside the project directory.
	opts.helm.linked = slices.ContainsFunc(baseline.Files, func(file release.File) bool { return file.Mode&os.ModeSymlink != 0 })
	project, err := renderProject(ctx, cmd, opts, []string{record.Chart.Ref}, record)
	if err != nil {
		return err
	}
	if len(opts.services) > 0 {
		services := withIngressService(opts.services, project.ingressService)
		_, _ = fmt.Fprintf(stderr, "NOTICE: the changes cover all generated files, but the upgrade deploys only these services and their dependencies: %s\n", strings.Join(services, ", "))
	}
	return printChanges(cmd.OutOrStdout(), opts, baseline, project)
}

// loadBaseline never falls back to another revision or the files on disk, which may come from a failed
// upgrade.
func loadBaseline(stderr io.Writer, tempDir string, record *release.Release) (*release.HistoryEntry, error) {
	history, err := release.LoadHistory(tempDir)
	if err != nil {
		return nil, errors.Wrap(err, "Read release history error")
	}
	baseline := history.Current(record)
	if baseline == nil {
		if err := unreadableError(history, record.Revision); err != nil {
			return nil, fmt.Errorf("nothing to compare with, the saved generated files of revision %d cannot be read: %w", record.Revision, err)
		}
		return nil, fmt.Errorf("revision %d has no saved generated files, so nothing can be compared. The history starts with the next successful upgrade. Run `teachart template` to see the full new output", record.Revision)
	}
	if failed := history.LatestFailed(record); failed != nil {
		_, _ = fmt.Fprintf(stderr, "NOTICE: the latest %s (revision %d) failed or was interrupted, so files on disk and containers may come from it. Comparing with revision %d, the last successful one\n",
			failed.Operation, failed.Release.Revision, record.Revision)
	}
	return baseline, nil
}

func printChanges(out io.Writer, opts *installOptions, baseline *release.HistoryEntry, project *renderedProject) error {
	outputDir, err := filepath.Abs(opts.GetTempDir())
	if err != nil {
		return err
	}
	projectDir, err := filepath.Abs(opts.GetProjectDir())
	if err != nil {
		return err
	}
	old := &baseline.Release
	var changes bytes.Buffer
	changed, err := diff.Write(&changes,
		diff.Side{Files: baseline.Files, ComposeFiles: baseline.ComposeFiles, Helm: isHelmRelease(old)},
		diff.Side{Files: project.files, ComposeFiles: project.composeFiles, Helm: isHelmRelease(&release.Release{Chart: project.chart})},
		diff.Options{
			OldLabel:    fmt.Sprintf("revision %d", old.Revision),
			NewLabel:    "upgrade",
			ShowSecrets: opts.showSecrets,
			OutputDir:   outputDir,
			ProjectDir:  projectDir,
			SecretEnv:   project.secretEnv,
		})
	if err != nil {
		return errors.Wrap(err, "Compare generated files error")
	}
	if !changed {
		changes.WriteString("No generated files would change.\n")
	}
	_, err = fmt.Fprintf(out, "Comparing revision %d (%s %s) with %s %s\n\n%s", old.Revision, old.Chart.Name, old.Chart.ChartVersion,
		project.chart.Name, project.chart.ChartVersion, changes.String())
	return err
}
