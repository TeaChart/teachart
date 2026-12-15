package cmd

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, c.Execute())
	assert.Equal(t, "test created\n", out.String())
	chart := filepath.Join(projectDir, "test")
	assert.FileExists(t, filepath.Join(chart, app.DefaultMetadataFileName))
	assert.FileExists(t, filepath.Join(chart, app.DefaultValuesFileName))
	assert.FileExists(t, filepath.Join(chart, "templates", "NOTES.txt"))
	assert.FileExists(t, filepath.Join(chart, "templates", "compose.yaml"))
	assert.NoFileExists(t, filepath.Join(chart, "NOTES.txt"))
}

func TestInitTemplateAndLint(t *testing.T) {
	project := t.TempDir()
	out, err := executeRoot(t, "init", "--name", "demo", "--project-directory", project)
	require.NoError(t, err, out)
	chart := filepath.Join(project, "demo")

	out, err = executeRoot(t, "template", "--dir", chart)
	require.NoError(t, err, out)
	assert.Contains(t, out, "# Notes for demo.")
	assert.Contains(t, out, `image: "nginx:alpine"`)

	out, err = executeRoot(t, "lint", chart)
	require.NoError(t, err, out)
	assert.Contains(t, out, "1 chart(s) linted, 0 chart(s) failed")
}
