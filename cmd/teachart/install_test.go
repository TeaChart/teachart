package cmd

import (
	"context"
	"crypto/rand"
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

	// Container-owned files can make t.TempDir cleanup fail.
	projectDir, err := os.MkdirTemp("", "teachart-install-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(projectDir) })

	c, err := NewRootCmd(ctx, options.NewGlobalOptions(app.DefaultRepoDir))
	assert.NoError(t, err)

	adminPassword, dbPassword := rand.Text(), rand.Text()
	tests := [][]string{
		{"repo", "add", "test", "https://github.com/TeaChart/gitea"},
		{"--project-directory", projectDir, "install", "test",
			"--set", "gitea.admin.password=" + adminPassword, "--set", "postgresql.auth.password=" + dbPassword},
		{"--project-directory", projectDir, "uninstall", "--volumes"},
		{"repo", "remove", "test"},
	}

	// Compose errors can quote rendered values.
	redact := strings.NewReplacer(adminPassword, "[redacted]", dbPassword, "[redacted]")
	for _, tt := range tests {
		c.SetArgs(tt)
		if err := c.Execute(); err != nil {
			t.Error(redact.Replace(err.Error()))
		}
	}
}
