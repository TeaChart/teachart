// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/release"
)

func TestStatusReleaseCommands(t *testing.T) {
	out, err := executeRoot(t, "status", "--help")
	require.NoError(t, err)
	assert.NotContains(t, out, "[SERVICE...]")
	_, err = executeRoot(t, "status", "web")
	require.ErrorContains(t, err, "web")
	for _, name := range []string{"status", "upgrade"} {
		project := t.TempDir()
		dir := filepath.Join(project, "custom")
		args := []string{name, "--project-directory", project, "--temp-dir-name", "custom"}
		_, err := executeRoot(t, args...)
		require.ErrorContains(t, err, "no teachart release found in "+dir)
		if name == "upgrade" {
			assert.ErrorContains(t, err, "install first")
		}
		require.NoError(t, os.Mkdir(dir, 0700))
		path := release.Path(dir)
		for _, data := range []string{"{bad", `{"schemaVersion":42}`} {
			require.NoError(t, os.WriteFile(path, []byte(data), 0600))
			_, err := executeRoot(t, args...)
			require.ErrorContains(t, err, path)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, data, string(got))
		}
	}
}

func TestStatusReleaseRepoURL(t *testing.T) {
	for _, suffix := range []string{"?access_token=sample-token", "#sample-fragment", "?", "?channel=stable#sample-fragment"} {
		r := &release.Release{Chart: release.Chart{RepoURL: "https://sample-user:sample-password@example.org/charts" + suffix}}
		out := releaseStatus(r)
		assert.Contains(t, out, "Repository: https://example.org/charts\n")
		assert.NotContains(t, out, "sample-")
	}
}

func TestStatusReleaseOutput(t *testing.T) {
	r := &release.Release{Project: "demo", Revision: 2, Chart: release.Chart{
		Name: "gitea", DetectedType: "teachart", Source: "git", Ref: "charts", Commit: "abc", ResolvedCommit: "abcdef",
		ChartVersion: "0.0.1", AppVersion: "nightly",
	}}
	out := releaseStatus(r)
	for _, field := range []string{"demo", "gitea (teachart)", "charts", "Requested commit: abc", "abcdef", "0.0.1", "nightly", "Revision: 2"} {
		assert.Contains(t, out, field)
	}
	var buf bytes.Buffer
	require.NoError(t, printContainers(&buf, nil))
	assert.Equal(t, "no containers\n", buf.String())
	buf.Reset()
	require.NoError(t, printContainers(&buf, []api.ContainerSummary{{
		Service: "web", Name: "demo-web-1", State: "running", Status: "Up",
		Publishers: api.PortPublishers{{URL: "0.0.0.0", PublishedPort: 3001, TargetPort: 3000, Protocol: "tcp"}},
	}, {Service: "db", Name: "demo-db-1", State: "exited", Status: "Exited"}}))
	assert.Equal(t, "SERVICE CONTAINER STATE STATUS PORTS web demo-web-1 running Up 0.0.0.0:3001->3000/tcp db demo-db-1 exited Exited", strings.Join(strings.Fields(buf.String()), " "))
}
