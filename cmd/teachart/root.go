// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

var rootDesc = "A tool for deploying multiple containers in one shot."

func NewRootCmd(ctx context.Context, globalOptions *options.GlobalOptions) (*cobra.Command, error) {
	cmd := &cobra.Command{
		Use:           "teachart",
		Short:         rootDesc,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(c *cobra.Command, args []string) error {
			name := globalOptions.TempDirName
			if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, `/\`) {
				return fmt.Errorf("invalid value for --temp-dir-name: %q (expected a single directory name)", name)
			}

			logLevel, err := logrus.ParseLevel(globalOptions.LogLevel)
			if err != nil {
				return err
			}

			switch {
			case globalOptions.Debug:
				logLevel = logrus.TraceLevel
			case globalOptions.Quiet:
				logLevel = logrus.WarnLevel
			}
			logrus.SetLevel(logLevel)
			return nil
		},
	}
	cmd.AddCommand(
		NewInitCmd(ctx, globalOptions),
		NewTemplateCmd(ctx, globalOptions),
		NewConvertCmd(ctx, globalOptions),
		NewShowCmd(ctx, globalOptions),
		NewLintCmd(ctx, globalOptions),
		NewPackageCmd(ctx, globalOptions),
		NewPushCmd(ctx, globalOptions),

		NewRepoCmd(ctx, globalOptions),
		NewInstallCmd(ctx, globalOptions),
		NewUpgradeCmd(ctx, globalOptions),
		NewDiffCmd(ctx, globalOptions),
		NewStatusCmd(ctx, globalOptions),
		NewHistoryCmd(ctx, globalOptions),
		NewRollbackCmd(ctx, globalOptions),
		NewUninstallCmd(ctx, globalOptions),
		NewListCmd(ctx, globalOptions),
		NewLogsCmd(ctx, globalOptions),

		NewVersionCmd(ctx, globalOptions),
	)

	flags := cmd.PersistentFlags()
	flags.BoolVarP(&globalOptions.Quiet, "quiet", "q", false, "Set log-level to warn.")
	flags.BoolVar(&globalOptions.Debug, "debug", false, "Set log-level to debug, this disables --quiet/-q.")
	flags.StringVar(&globalOptions.LogLevel, "log-level", "info", "Set log level, default is \"info\". Will be ignored when --debug or --quiet/-q is set.")
	flags.StringVar(&globalOptions.ProjectDir, "project-directory", "", "project directory for the docker compose.")
	flags.StringVarP(&globalOptions.ProjectName, "project-name", "p", "", "Docker Compose project name (also the Helm release name)")
	flags.StringVar(&globalOptions.TempDirName, "temp-dir-name", app.DefaultTempDirName, "Directory name for generated Docker Compose files within the project.")
	flags.BoolP("help", "h", false, "help for teachart")

	return cmd, nil
}
