// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/options"
	"go.szostok.io/version"
	"gopkg.in/yaml.v3"
)

func releaseVersionInfo() version.Info {
	return version.Info{
		Version:    "v0.1.0-rc.1",
		GitCommit:  "ac4be03",
		BuildDate:  "2026-12-15T19:28:00Z",
		CommitDate: "2026-12-15T19:27:22Z",
		GoVersion:  "go1.27.0",
		Platform:   "linux/amd64",
	}
}

func executeVersion(t *testing.T, info version.Info, args ...string) (string, error) {
	t.Helper()
	cmd := newVersionCmd(options.NewGlobalOptions(t.TempDir()), info)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestVersionText(t *testing.T) {
	info := releaseVersionInfo()
	out, err := executeVersion(t, info)
	require.NoError(t, err)
	require.Equal(t, []string{
		"teachart version " + info.Version,
		"commit: " + info.GitCommit,
		"build date: " + info.BuildDate,
		"commit date: " + info.CommitDate,
		"go version: " + info.GoVersion,
		"platform: " + info.Platform,
		"",
	}, strings.Split(out, "\n"))
}

func TestVersionShort(t *testing.T) {
	info := releaseVersionInfo()
	for _, args := range [][]string{{"--short"}, {"--short", "--format", "json"}, {"--short", "--format", "yaml"}} {
		out, err := executeVersion(t, info, args...)
		require.NoError(t, err)
		require.Equal(t, "v0.1.0-rc.1\n", out)
	}
}

func TestVersionDevelopment(t *testing.T) {
	info := version.Info{
		Version:   "v0.0.0-20261215192722-ac4be034278c",
		GitCommit: "ac4be034278cc0d869903e938888f5d4387fba83",
		BuildDate: "N/A",
	}
	out, err := executeVersion(t, info, "--short")
	require.NoError(t, err)
	require.Equal(t, "(devel)\n", out)
}

func TestVersionFormats(t *testing.T) {
	info := releaseVersionInfo()
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			out, err := executeVersion(t, info, "--format", format)
			require.NoError(t, err)
			var fields map[string]any
			if format == "json" {
				require.NoError(t, json.Unmarshal([]byte(out), &fields))
			} else {
				require.NoError(t, yaml.Unmarshal([]byte(out), &fields))
			}
			require.Equal(t, info.Version, fields["version"])
			require.Equal(t, info.GitCommit, fields["gitCommit"])
			require.Equal(t, info.BuildDate, fields["buildDate"])
			require.Equal(t, info.CommitDate, fields["commitDate"])
			require.Equal(t, info.GoVersion, fields["goVersion"])
			require.Equal(t, info.Platform, fields["platform"])
		})
	}
}

func TestVersionInvalidFormat(t *testing.T) {
	for _, args := range [][]string{{"--format", "xml"}, {"--short", "--format", "xml"}} {
		out, err := executeVersion(t, releaseVersionInfo(), args...)
		require.ErrorContains(t, err, "text|json|yaml")
		require.Empty(t, out)
	}
}
