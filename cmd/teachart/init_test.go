package cmd

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestInit(t *testing.T) {
	ctx := context.Background()

	var out bytes.Buffer
	projectDir := t.TempDir()
	opts := options.NewGlobalOptions(app.DefaultRepoDir)
	opts.ProjectDir = projectDir
	c := NewInitCmd(ctx, opts)
	c.SetOut(&out)
	c.SetArgs([]string{"--name", "test"})
	assert.NoError(t, c.Execute())
	assert.Equal(t, "test created\n", out.String())
	assert.FileExists(t, filepath.Join(projectDir, "test", app.DefaultMetadataFileName))
}
