// Copyright © 2024 TeaChart Authors

package cmd

import (
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireDocker(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker daemon is not available")
	}
}

func TestInstallHelmChartServesTheNodePortAndUninstalls(t *testing.T) {
	requireDocker(t)

	projectDir := t.TempDir()
	chartDir, err := filepath.Abs(helmChartDir)
	require.NoError(t, err)
	common := []string{"-p", "teachart-e2e", "--project-directory", projectDir}

	t.Cleanup(func() {
		_, _, _ = runTeachart(t, append([]string{"uninstall"}, common...)...)
	})

	stdout, _, err := runTeachart(t, append([]string{"install", chartDir}, common...)...)
	require.NoError(t, err)
	assert.Contains(t, stdout, "installed")

	var body string
	require.Eventually(t, func() bool {
		response, err := http.Get("http://localhost:30080/")
		if err != nil {
			return false
		}
		defer func() { _ = response.Body.Close() }()
		content, err := io.ReadAll(response.Body)
		body = string(content)
		return err == nil && response.StatusCode == http.StatusOK
	}, 60*time.Second, time.Second)
	assert.Contains(t, body, "hello from teachart-e2e")

	_, _, err = runTeachart(t, append([]string{"uninstall"}, common...)...)
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(projectDir, ".teachart"))
}
