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

func executeVersion(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewVersionCmd(t.Context(), options.NewGlobalOptions(t.TempDir()))
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestVersionText(t *testing.T) {
	out, err := executeVersion(t)
	require.NoError(t, err)
	info := version.Get()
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
	for _, args := range [][]string{{"--short"}, {"--short", "--format", "json"}, {"--short", "--format", "yaml"}} {
		out, err := executeVersion(t, args...)
		require.NoError(t, err)
		require.Equal(t, version.Get().Version+"\n", out)
	}
}

func TestVersionFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			out, err := executeVersion(t, "--format", format)
			require.NoError(t, err)
			var fields map[string]any
			if format == "json" {
				require.NoError(t, json.Unmarshal([]byte(out), &fields))
			} else {
				require.NoError(t, yaml.Unmarshal([]byte(out), &fields))
			}
			info := version.Get()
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
		out, err := executeVersion(t, args...)
		require.ErrorContains(t, err, "text|json|yaml")
		require.Empty(t, out)
	}
}
