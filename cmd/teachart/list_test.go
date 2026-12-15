// Copyright © 2024 TeaChart Authors

package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestListAlias(t *testing.T) {
	root, err := NewRootCmd(t.Context(), options.NewGlobalOptions(app.DefaultRepoDir))
	require.NoError(t, err)
	cmd, _, err := root.Find([]string{"ls"})
	require.NoError(t, err)
	require.Equal(t, "list", cmd.Name())
	require.NoError(t, cmd.ValidateArgs(nil))
	require.Error(t, cmd.ValidateArgs([]string{"extra"}))
}
