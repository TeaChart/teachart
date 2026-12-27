// Copyright © 2026 TeaChart Authors

package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/options"
)

func NewPushCmd(ctx context.Context, _ *options.GlobalOptions) *cobra.Command {
	opts := helmchart.PushOptions{}
	cmd := &cobra.Command{
		Use:   "push ARCHIVE oci://HOST/PATH",
		Short: "Push a packaged TeaChart chart to an OCI registry.",
		Long: `Push an archive created by ` + "`teachart package`" + ` to HOST/PATH/<name>:<version> in an OCI registry.

The name and version are read from the archive. The version must be complete, such as 1.0.0.
Without --username and --password, the logins saved by ` + "`docker login` or `helm registry login`" + ` are used.`,
		Example: `  teachart package ./demo
  teachart push demo-0.1.0.tgz oci://registry.example.com/charts`,
		Args: ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pushed, err := helmchart.Push(ctx, args[0], args[1], opts)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Pushed: %s\nDigest: %s\n", pushed.Ref, pushed.Digest)
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVarP(&opts.Username, "username", "u", "", "username for the registry")
	flags.StringVar(&opts.Password, "password", "", "password for the registry")
	flags.BoolVarP(&opts.Force, "force", "f", false, "overwrite the version if it already exists")
	return cmd
}
