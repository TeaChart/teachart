package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestLint(t *testing.T) {
	ctx := context.Background()

	var out bytes.Buffer
	c := NewLintCmd(ctx, options.NewGlobalOptions(app.DefaultRepoDir))
	c.SetOut(&out)
	c.SetArgs(strings.Split("../../tests/data/chart -f ../../tests/data/values.yaml", " "))
	assert.NoError(t, c.Execute())
	assert.Contains(t, out.String(), "1 chart(s) linted, 0 chart(s) failed")
}

func TestLintGiteaChart(t *testing.T) {
	ctx := context.Background()
	globalOpts := options.NewGlobalOptions(app.DefaultRepoDir)
	repoName := "lint-gitea"

	repoCmd := NewRepoCmd(ctx, globalOpts)
	repoCmd.SetArgs([]string{"add", repoName, "https://github.com/TeaChart/gitea", "--force"})
	t.Cleanup(func() {
		repoCmd.SetArgs([]string{"remove", repoName})
		assert.NoError(t, repoCmd.Execute())
	})
	assert.NoError(t, repoCmd.Execute())

	var out bytes.Buffer
	lintCmd := NewLintCmd(ctx, globalOpts)
	lintCmd.SetOut(&out)
	lintCmd.SetArgs([]string{filepath.Join(globalOpts.GetRepoRootDir(), repoName)})
	assert.NoError(t, lintCmd.Execute())
	assert.Contains(t, out.String(), "0 chart(s) failed")
}
