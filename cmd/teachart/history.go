// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

func NewHistoryCmd(_ context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "history",
		Short: "List the revisions of the installed chart",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			current, history, err := readHistory(globalOptions.GetTempDir())
			if err != nil {
				return err
			}
			for _, u := range history.Unreadable {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "WARNING: cannot read revision %d: %s\n", u.Revision, u.Err)
			}
			if len(history.Entries) > 0 {
				return printHistory(cmd.OutOrStdout(), history, current)
			}
			if len(history.Unreadable) == 0 {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Revision %d has no history. The history starts with the next upgrade.\n", current.Revision)
			}
			return err
		},
	}
}

// readHistory returns release.ErrNotFound if there is neither a record nor a history. The record is nil
// if only the history exists.
func readHistory(tempDir string) (*release.Release, *release.History, error) {
	current, readErr := release.Read(tempDir)
	if readErr != nil && !errors.Is(readErr, release.ErrNotFound) {
		return nil, nil, readErr
	}
	history, err := release.LoadHistory(tempDir)
	if err != nil {
		return nil, nil, err
	}
	if current == nil && len(history.Entries) == 0 && len(history.Unreadable) == 0 {
		return nil, nil, readErr
	}
	return current, history, nil
}

func printHistory(out io.Writer, history *release.History, current *release.Release) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "REVISION\tUPDATED\tSTATUS\tCHART\tCHART VERSION\tAPP VERSION\tDESCRIPTION"); err != nil {
		return err
	}
	for _, e := range history.Entries {
		r := &e.Release
		if _, err := fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Revision, r.UpdatedAt.UTC().Format(time.RFC3339),
			history.Status(e, current), r.Chart.Name, r.Chart.ChartVersion, r.Chart.AppVersion, describeOperation(e)); err != nil {
			return err
		}
	}
	return w.Flush()
}

func describeOperation(e *release.HistoryEntry) string {
	switch e.Operation {
	case release.OperationInstall:
		return "Install"
	case release.OperationUpgrade:
		return "Upgrade"
	default:
		return fmt.Sprintf("Rollback to %d", e.Target)
	}
}
