// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

func NewStatusCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the installed chart and its containers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := release.Read(globalOptions.GetTempDir())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			text := releaseStatus(r)
			if history, err := release.LoadHistory(globalOptions.GetTempDir()); err == nil {
				text += failureStatus(history, r, globalOptions.GetProjectName(), globalOptions.GetTempDir())
			}
			if _, err := fmt.Fprintln(out, text); err != nil {
				return err
			}
			client, err := compose.NewClient(nil, globalOptions.GetProjectOptions())
			if err != nil {
				return err
			}
			containers, err := client.Ps(ctx, globalOptions.GetProjectName(), true)
			if err != nil {
				return err
			}
			return printContainers(out, containers)
		},
	}
}

func releaseStatus(r *release.Release) string {
	var b strings.Builder
	c := r.Chart
	fmt.Fprintf(&b, "Project: %s\nChart: %s (%s)\nSource: %s\n", r.Project, c.Name, c.DetectedType, c.Ref)
	if repoURL, err := publicRepoURL(c.RepoURL); err == nil && repoURL != "" {
		if i := strings.IndexAny(repoURL, "?#"); i >= 0 {
			repoURL = repoURL[:i]
		}
		fmt.Fprintf(&b, "Repository: %s\n", repoURL)
	}
	if c.Commit != "" {
		fmt.Fprintf(&b, "Requested commit: %s\n", c.Commit)
	} else {
		fmt.Fprintf(&b, "Requested version: %s\n", c.Version)
	}
	fmt.Fprintf(&b, "Chart version: %s\nApp version: %s\n", c.ChartVersion, c.AppVersion)
	if c.Source == "git" {
		fmt.Fprintf(&b, "Resolved commit: %s\n", c.ResolvedCommit)
	}
	fmt.Fprintf(&b, "Revision: %d\nUpdated: %s\n", r.Revision, r.UpdatedAt.Format(time.RFC3339))
	return b.String()
}

func failureStatus(history *release.History, current *release.Release, projectName, tempDir string) string {
	failed := history.LatestFailed(current)
	if failed == nil {
		return ""
	}
	result := "failed"
	if failed.Status == release.StatusPending {
		result = "was interrupted"
	}
	line := fmt.Sprintf("Latest operation: revision %d %s", failed.Release.Revision, result)
	if target, err := history.DefaultTarget(current); err == nil && checkRollback(projectName, tempDir, target) == nil {
		line += fmt.Sprintf(", run `teachart rollback` to return to revision %d", target.Release.Revision)
	}
	return line + "\n"
}

func printContainers(out io.Writer, containers []api.ContainerSummary) error {
	if len(containers) == 0 {
		_, err := fmt.Fprintln(out, "no containers")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "SERVICE\tCONTAINER\tSTATE\tSTATUS\tPORTS"); err != nil {
		return err
	}
	for _, c := range containers {
		var ports []string
		for _, p := range c.Publishers {
			port := fmt.Sprintf("%d/%s", p.TargetPort, p.Protocol)
			if p.PublishedPort != 0 {
				port = p.HostPort() + "->" + port
			}
			ports = append(ports, port)
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.Service, c.Name, c.State, c.Status, strings.Join(ports, ", ")); err != nil {
			return err
		}
	}
	return w.Flush()
}
