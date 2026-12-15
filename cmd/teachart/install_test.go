package cmd

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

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

	tests := [][]string{
		{"repo", "add", "test", "https://github.com/TeaChart/gitea"},
		{"--project-directory", projectDir, "install", "test"},
		{"--project-directory", projectDir, "uninstall"},
		{"repo", "remove", "test"},
	}

	for _, tt := range tests {
		c.SetArgs(tt)
		assert.NoError(t, c.Execute())
	}
}
