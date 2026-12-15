// Copyright © 2024 TeaChart Authors

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/yp05327/teachart/pkg/options"
	"go.szostok.io/version"
	"gopkg.in/yaml.v3"
)

func NewVersionCmd(ctx context.Context, globalOptions *options.GlobalOptions) *cobra.Command {
	return newVersionCmd(globalOptions, *version.Get())
}

func newVersionCmd(globalOptions *options.GlobalOptions, info version.Info) *cobra.Command {
	versionOptions := options.NewVersionOptions(globalOptions)

	cmd := &cobra.Command{
		Use:   "version",
		Short: "print the version information",
		Args:  NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVersion(cmd.OutOrStdout(), versionOptions, info)
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&versionOptions.Short, "short", false, "only print version number")
	flags.StringVar(&versionOptions.Format, "format", "text", "output format (text|json|yaml)")

	return cmd
}

func runVersion(out io.Writer, opts *options.VersionOptions, info version.Info) error {
	if opts.Format != "text" && opts.Format != "json" && opts.Format != "yaml" {
		return fmt.Errorf("invalid version format %q (expected text|json|yaml)", opts.Format)
	}

	// Go 1.24+ derives a module version from local VCS data even without our build flags.
	if info.BuildDate == "N/A" && info.GitCommit != "N/A" {
		info.Version = "(devel)"
	}
	if opts.Short {
		_, err := fmt.Fprintln(out, info.Version)
		return err
	}

	switch opts.Format {
	case "json":
		return json.NewEncoder(out).Encode(&info)
	case "yaml":
		return yaml.NewEncoder(out).Encode(&info)
	default:
		_, err := fmt.Fprintf(out, "teachart version %s\ncommit: %s\nbuild date: %s\ncommit date: %s\ngo version: %s\nplatform: %s\n",
			info.Version, info.GitCommit, info.BuildDate, info.CommitDate, info.GoVersion, info.Platform)
		return err
	}
}
