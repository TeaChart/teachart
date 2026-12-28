// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
)

type uninstallOptions struct {
	*options.GlobalOptions
	*compose_cmd.ProjectOptions
	*downOptions

	cleanTemp bool
}

type downOptions struct {
	removeOrphans bool
	timeChanged   bool
	timeout       int
	volumes       bool
	images        string
}

func NewUninstallCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	opts := &uninstallOptions{
		GlobalOptions: globalOptions,
		downOptions:   &downOptions{},
	}

	cmd := &cobra.Command{
		Use:        "uninstall [SERVICE...]",
		Aliases:    []string{"del", "delete", "un"},
		SuggestFor: []string{"remove", "rm"},
		Short:      "uninstall a deploy",
		PreRunE: compose_cmd.AdaptCmd(func(ctx context.Context, cmd *cobra.Command, args []string) error {
			opts.timeChanged = cmd.Flags().Changed("timeout")
			if opts.images != "" {
				if opts.images != "all" && opts.images != "local" {
					return fmt.Errorf("invalid value for --rmi: %q", opts.images)
				}
			}
			return nil
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			services := uniqueServices(args)
			project, recorded, err := uninstallProject(globalOptions, services)
			if err != nil {
				return err
			}
			omitted := globalOptions.ProjectName == ""
			if recorded && omitted {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "NOTICE: uninstalling project %q from the install record\n", project)
			}

			projectOptions := opts.GetProjectOptions()
			projectOptions.ProjectName = project
			client, err := compose.NewClient(services, projectOptions)
			if err != nil {
				return errors.Wrap(err, "Create compose client error")
			}
			if !recorded && omitted && len(services) == 0 {
				if err := checkUnrecordedProject(ctx, client, opts.GetTempDir()); err != nil {
					return err
				}
			}

			return runUninstall(ctx, client, opts, services)
		},
	}

	flags := cmd.Flags()
	addDownFlags(flags, opts.downOptions)
	flags.BoolVar(&opts.cleanTemp, "clean-temp", true, "cleanup the temp folder after remove all containers. default is true")

	return cmd
}

func (o *downOptions) toDownOptions() api.DownOptions {
	down := api.DownOptions{
		RemoveOrphans: o.removeOrphans,
		Volumes:       o.volumes,
		Images:        api.ImagePruneMode(o.images),
	}
	if o.timeChanged {
		timeout := time.Duration(o.timeout) * time.Second
		down.Timeout = &timeout
	}
	return down
}

func uninstallProject(global *options.GlobalOptions, services []string) (project string, recorded bool, err error) {
	tempDir := global.GetTempDir()
	project, err = readRecordedProject(tempDir)
	if err != nil {
		return "", false, fmt.Errorf("cannot read the install record, nothing was changed: %w", err)
	}
	if project == "" {
		return global.GetProjectName(), false, nil
	}
	if global.ProjectName != "" && !strings.EqualFold(global.ProjectName, project) {
		command := strings.Join(append([]string{"teachart uninstall -p", project}, services...), " ")
		return "", false, fmt.Errorf("project %q does not match project %q of the install record in %s, nothing was changed, run %s",
			global.ProjectName, project, tempDir, command)
	}
	return project, true, nil
}

// readRecordedProject falls back to the history, which a failed first install leaves without a release
// record. It returns an empty name if there is neither.
func readRecordedProject(tempDir string) (string, error) {
	r, err := release.Read(tempDir)
	if err == nil {
		return r.Project, nil
	}
	if !errors.Is(err, release.ErrNotFound) {
		return "", err
	}
	history, err := release.LoadHistory(tempDir)
	if err != nil {
		return "", err
	}
	if len(history.Entries) > 0 {
		return history.Entries[0].Release.Project, nil
	}
	if len(history.Unreadable) > 0 {
		return "", fmt.Errorf("no readable revision in %s: %w", release.HistoryPath(tempDir), history.Unreadable[0].Err)
	}
	return "", nil
}

// checkUnrecordedProject fails if the directory name is probably not the name of the installed project.
func checkUnrecordedProject(ctx context.Context, client *compose.Client, tempDir string) error {
	if _, err := os.Lstat(tempDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	containers, err := client.ContainerServices(ctx, true)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return fmt.Errorf("no install record in %s and project %q has no containers, nothing was changed, pass -p to name the project to uninstall",
			tempDir, client.ProjectName)
	}
	return nil
}

func runUninstall(ctx context.Context, client *compose.Client, opts *uninstallOptions, services []string) error {
	down := opts.toDownOptions()
	if len(services) > 0 {
		installed, err := client.ContainerServices(ctx, down.RemoveOrphans)
		if err != nil {
			return err
		}
		if err := validateUninstallServices(services, installed); err != nil {
			return err
		}
	}
	if err := client.Down(ctx, down); err != nil {
		return errors.Wrap(err, "Uninstall error")
	}

	var remaining []string
	if opts.cleanTemp && len(services) > 0 {
		var err error
		remaining, err = client.ContainerServices(ctx, true)
		if err != nil {
			return err
		}
	}
	return cleanupUninstall(opts.GetTempDir(), opts.cleanTemp, services, remaining)
}

func cleanupUninstall(dir string, cleanTemp bool, services, remaining []string) error {
	if len(services) == 0 && !cleanTemp {
		return release.Remove(dir)
	}
	if !shouldRemoveTempDir(cleanTemp, services, remaining) {
		return nil
	}
	if len(services) > 0 {
		return release.CleanDir(dir)
	}
	return errors.Wrap(os.RemoveAll(dir), "Remove temp directory error")
}
