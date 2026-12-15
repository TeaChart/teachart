// Copyright © 2024 TeaChart Authors

package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestLogsFlags(t *testing.T) {
	root, err := NewRootCmd(t.Context(), options.NewGlobalOptions(app.DefaultRepoDir))
	require.NoError(t, err)
	cmd, _, err := root.Find([]string{"logs"})
	require.NoError(t, err)
	require.Equal(t, "logs", cmd.Name())
	flags := cmd.Flags()
	for _, tc := range []struct{ name, short, value string }{
		{"follow", "f", "false"},
		{"tail", "n", "all"},
		{"since", "", ""},
		{"until", "", ""},
		{"timestamps", "t", "false"},
		{"no-color", "", "false"},
		{"no-log-prefix", "", "false"},
	} {
		flag := flags.Lookup(tc.name)
		require.NotNil(t, flag, tc.name)
		require.Equal(t, tc.short, flag.Shorthand, tc.name)
		require.Equal(t, tc.value, flag.DefValue, tc.name)
	}
	require.NoError(t, cmd.ParseFlags([]string{"web", "-f", "-n", "5", "-t", "--since=1h", "--until=5m", "--no-color", "--no-log-prefix"}))
	require.Equal(t, []string{"web"}, flags.Args())
}
