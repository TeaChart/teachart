// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"slices"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/compose"
	"github.com/yp05327/teachart/pkg/options"
)

func NewLogsCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	var opts api.LogOptions
	var noColor, noPrefix bool
	cmd := &cobra.Command{
		Use:   "logs [SERVICE...]",
		Short: "View logs for the current project",
		RunE: func(cmd *cobra.Command, args []string) error {
			services := uniqueServices(args)
			client, err := compose.NewClient(services, globalOptions.GetProjectOptions())
			if err != nil {
				return err
			}
			installed, err := client.ContainerServices(ctx, false)
			if err != nil {
				return err
			}
			if len(installed) == 0 {
				return fmt.Errorf("project %q is not deployed", client.ProjectName)
			}
			for _, name := range services {
				if !slices.Contains(installed, name) {
					return fmt.Errorf("no such service: %s", name)
				}
			}
			return client.Logs(ctx, client.ProjectName, services, opts, cmd.OutOrStdout(), cmd.ErrOrStderr(), noColor, noPrefix)
		},
	}
	flags := cmd.Flags()
	flags.BoolVarP(&opts.Follow, "follow", "f", false, "Follow log output")
	flags.StringVarP(&opts.Tail, "tail", "n", "all", "Number of lines to show from the end of each container's logs")
	flags.StringVar(&opts.Since, "since", "", "Show logs since a timestamp or relative time (e.g. 42m)")
	flags.StringVar(&opts.Until, "until", "", "Show logs before a timestamp or relative time (e.g. 42m)")
	flags.BoolVarP(&opts.Timestamps, "timestamps", "t", false, "Show timestamps")
	flags.BoolVar(&noColor, "no-color", false, "Disable colored output")
	flags.BoolVar(&noPrefix, "no-log-prefix", false, "Omit the container prefix from log lines")
	return cmd
}
