// Copyright © 2024 TeaChart Authors

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writePackageChart(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "source")
	require.NoError(t, os.Mkdir(dir, 0o755))
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return dir
}

func TestPackagePrintsPath(t *testing.T) {
	dir := writePackageChart(t, map[string]string{"Chart.yaml": "name: demo\nversion: 0.1.0\n"})
	t.Chdir(t.TempDir())
	want, err := filepath.Abs("demo-0.1.0.tgz")
	require.NoError(t, err)
	stdout, _, err := runTeachart(t, "package", dir)
	require.NoError(t, err)
	require.Equal(t, "Successfully packaged chart and saved it to: "+want+"\n", stdout)
	require.FileExists(t, want)
}

func TestPackageRejectsInvalidInput(t *testing.T) {
	const valid = "name: demo\nversion: 0.1.0\n"
	chart := func(metadata string) []string {
		return []string{writePackageChart(t, map[string]string{"Chart.yaml": metadata})}
	}
	validDir := chart(valid)[0]

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no arguments", nil, "accepts 1 arg(s), received 0"},
		{"two arguments", []string{validDir, validDir}, "accepts 1 arg(s), received 2"},
		{"missing path", []string{filepath.Join(validDir, "missing")}, "cannot package chart"},
		{"file", []string{filepath.Join(validDir, "Chart.yaml")}, "is not a directory"},
		{"missing Chart.yaml", []string{writePackageChart(t, map[string]string{"values.yaml": "a: 1\n"})}, "Chart.yaml file is missing"},
		{"missing name", chart("version: 0.1.0\n"), "name is required"},
		{"missing version", chart("name: demo\n"), "version is required"},
		{"invalid version", chart("name: demo\nversion: not-a-version\n"), "is invalid"},
		{"current directory name", chart("name: .\nversion: 0.1.0\n"), "is not allowed"},
		{"parent directory name", chart("name: ..\nversion: 0.1.0\n"), "is not allowed"},
		{"name with slash", chart("name: ../demo\nversion: 0.1.0\n"), "is invalid"},
		{"name with backslash", chart("name: '..\\demo'\nversion: 0.1.0\n"), "is invalid"},
		{"standard Helm chart", chart("apiVersion: v2\n" + valid), "helm package"},
		{"standard Helm subchart", []string{writePackageChart(t, map[string]string{
			"Chart.yaml":              valid,
			"charts/cache/Chart.yaml": "apiVersion: v1\nname: cache\nversion: 1.0.0\n",
		})}, `"cache" is a standard Helm chart`},
		{"nested standard Helm subchart", []string{writePackageChart(t, map[string]string{
			"Chart.yaml":                            valid,
			"charts/middle/Chart.yaml":              "name: middle\nversion: 1.0.0\n",
			"charts/middle/charts/cache/Chart.yaml": "apiVersion: v2\nname: cache\nversion: 1.0.0\n",
		})}, `"cache" is a standard Helm chart`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			destination := filepath.Join(root, "parent", "out")
			args := append([]string{"package", "-d", destination}, tc.args...)
			stdout, _, err := runTeachart(t, args...)
			require.ErrorContains(t, err, tc.want)
			require.Empty(t, stdout)
			entries, err := os.ReadDir(root)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}
