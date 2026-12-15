package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestInstallRejectsChartWithoutComposeFiles(t *testing.T) {
	chart := newLintChart(t, "NOTES.txt", "Installation notes")
	project := t.TempDir()
	const config = "services:\n  unrelated:\n    image: busybox\n"
	require.NoError(t, os.WriteFile(filepath.Join(project, "compose.yaml"), []byte(config), 0644))

	_, err := executeRoot(t, "install", "--dir", chart, "--project-directory", project, "--scale", "app=2")
	require.EqualError(t, err, "chart rendered no non-empty Compose files (.yaml or .yml)")
}

func TestInstallAndUninstall(t *testing.T) {
	ctx := context.Background()

	c, err := NewRootCmd(ctx, options.NewGlobalOptions(app.DefaultRepoDir))
	assert.NoError(t, err)

	tests := []string{
		"repo add test https://github.com/TeaChart/gitea",
		"install test",
		"uninstall",
		"repo remove test",
	}

	for _, tt := range tests {
		c.SetArgs(strings.Split(tt, " "))
		assert.NoError(t, c.Execute())
	}
}
