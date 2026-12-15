package cmd

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func executeRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	traverse, level := cobra.EnableTraverseRunHooks, logrus.GetLevel()
	t.Cleanup(func() {
		cobra.EnableTraverseRunHooks = traverse
		logrus.SetLevel(level)
	})
	cobra.EnableTraverseRunHooks = true
	cmd, err := NewRootCmd(t.Context(), options.NewGlobalOptions(app.DefaultRepoDir))
	require.NoError(t, err)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), err
}

func TestRootReturnsLintError(t *testing.T) {
	out, err := executeRoot(t, "lint", filepath.Join(t.TempDir(), "missing"))
	require.EqualError(t, err, "1 of 1 chart(s) failed lint")
	require.Contains(t, out, "1 chart(s) linted, 1 chart(s) failed")
}

func TestRootTempDirName(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "/tmp", `C:\tmp`} {
		_, err := executeRoot(t, "version", "--temp-dir-name="+name)
		require.ErrorContains(t, err, "invalid value for --temp-dir-name", "name %q", name)
	}
	for _, args := range [][]string{{"repo", "list"}, {"uninstall", "--rmi", "foo"}, {"install"}, {"template"}} {
		_, err := executeRoot(t, append(args, "--temp-dir-name=..")...)
		require.ErrorContains(t, err, "invalid value for --temp-dir-name", "%v", args)
	}
	_, err := executeRoot(t, "version", "--temp-dir-name=.gen")
	require.NoError(t, err)
}

func TestRootRejectsComposeBin(t *testing.T) {
	_, err := executeRoot(t, "version", "--compose-bin", "docker")
	require.ErrorContains(t, err, "unknown flag: --compose-bin")
}
