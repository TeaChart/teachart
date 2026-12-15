// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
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

const (
	helmChartDir     = "../../tests/data/helm-chart"
	teachartChartDir = "../../tests/data/chart"
)

func runTeachart(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root, err := NewRootCmd(context.Background(), options.NewGlobalOptions(app.DefaultRepoDir))
	require.NoError(t, err)

	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func convertHelmTestChart(t *testing.T, extraArgs ...string) (outputDir, stdout, stderr string, err error) {
	t.Helper()
	outputDir = filepath.Join(t.TempDir(), "out")
	args := append([]string{"convert", helmChartDir, "-p", "demo", "-o", outputDir}, extraArgs...)
	stdout, stderr, err = runTeachart(t, args...)
	return outputDir, stdout, stderr, err
}

func TestConvertWritesComposeProject(t *testing.T) {
	outputDir, stdout, stderr, err := convertHelmTestChart(t)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "compose.yaml"))
	require.NoError(t, err)
	compose := string(content)
	assert.Contains(t, compose, "name: demo")
	for _, service := range []string{"web:", "web-init-init:", "backend:", "cache:"} {
		assert.Contains(t, compose, service)
	}
	assert.Regexp(t, `(?m)^  \S*pre-install\S*:`, compose)

	assert.Contains(t, stderr, "Ingress")
	assert.Equal(t, outputDir, lastLine(stdout))
}

func TestConvertRefusesNonEmptyOutputUnlessForced(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t)
	require.NoError(t, err)
	marker := filepath.Join(outputDir, "stale.txt")
	require.NoError(t, os.WriteFile(marker, []byte("old"), 0o644))

	args := []string{"convert", helmChartDir, "-p", "demo", "-o", outputDir}
	_, _, err = runTeachart(t, args...)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not empty")
	assert.FileExists(t, marker)

	_, _, err = runTeachart(t, append(args, "--force")...)
	require.NoError(t, err)
	assert.NoFileExists(t, marker)
	assert.FileExists(t, filepath.Join(outputDir, "compose.yaml"))
}

func TestConvertStrictFailsAndWritesNothing(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--strict")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ingress")
	assert.NoDirExists(t, outputDir)
}

func TestConvertFailureDoesNotCreateOutputDir(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--set", "web.service.nodePort=99")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nodePort")
	assert.NoDirExists(t, outputDir)
}

func TestConvertRejectsEmptyImageNamingTheService(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--set", "web.image.repository=")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "service demo-web")
	assert.NoDirExists(t, outputDir)
}

func TestConvertRejectsRepoWithOCIReference(t *testing.T) {
	outputDir := filepath.Join(t.TempDir(), "out")
	_, _, err := runTeachart(t, "convert", "oci://example.invalid/charts/podinfo",
		"--repo", "https://example.invalid/charts", "-o", outputDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--repo")
	assert.NoDirExists(t, outputDir)
}

func TestConvertRejectsTeachartChart(t *testing.T) {
	_, _, err := runTeachart(t, "convert", teachartChartDir, "-o", filepath.Join(t.TempDir(), "out"))
	require.Error(t, err)
}

func TestTemplateDefaultPrintsTheConvertedComposeYAML(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t)
	require.NoError(t, err)
	written, err := os.ReadFile(filepath.Join(outputDir, "compose.yaml"))
	require.NoError(t, err)

	stdout, stderr, err := runTeachart(t, "template", helmChartDir, "-p", "demo")
	require.NoError(t, err)
	assert.Equal(t, string(written), stdout)
	assert.Contains(t, stderr, "Ingress")
}

func TestTemplateShowManifestsPrintsRenderedKubernetesResources(t *testing.T) {
	stdout, _, err := runTeachart(t, "template", helmChartDir, "-p", "demo", "--show-manifests")
	require.NoError(t, err)
	assert.Contains(t, stdout, "kind: Deployment")
	assert.Contains(t, stdout, "demo-web")
	assert.NotContains(t, stdout, "services:")
}

func TestForcingTeachartTypeOnHelmChartSuggestsWrongChartType(t *testing.T) {
	_, _, err := runTeachart(t, "template", helmChartDir, "-p", "demo", "--chart-type", "teachart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chart type may be wrong")
}

func TestForcingHelmTypeOnTeachartChartSuggestsWrongChartType(t *testing.T) {
	for _, extraArgs := range [][]string{{}, {"--show-manifests"}} {
		args := append([]string{"template", teachartChartDir, "-p", "demo", "--chart-type", "helm"}, extraArgs...)
		_, _, err := runTeachart(t, args...)
		require.Error(t, err, extraArgs)
		assert.Contains(t, strings.ToLower(err.Error()), "chart type", extraArgs)
	}
}

func TestLintHelmChartReportsSkippedResources(t *testing.T) {
	stdout, stderr, err := runTeachart(t, "lint", helmChartDir, "-p", "demo", "-q")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Ingress")
	assert.Contains(t, stdout, "1 chart(s) linted, 0 chart(s) failed")
	assert.NotContains(t, stdout, "services:")
}
