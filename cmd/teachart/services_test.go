package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitInstallArgs(t *testing.T) {
	for _, tc := range []struct {
		name, dir             string
		args, chart, services []string
	}{
		{"missing chart", "", nil, nil, nil},
		{"chart only", "", []string{"demo"}, []string{"demo"}, nil},
		{"directory only", "./demo", nil, nil, nil},
		{"chart and services", "", []string{"demo", "demo", "db", "demo"}, []string{"demo"}, []string{"demo", "db"}},
		{"directory and services", "./demo", []string{"web", "db", "web"}, nil, []string{"web", "db"}},
		{"repeated path is a service", "./demo", []string{"./demo"}, nil, []string{"./demo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart, services := splitInstallArgs(tc.dir, tc.args)
			assert.Equal(t, tc.chart, chart)
			assert.Equal(t, tc.services, services)
		})
	}
}

func TestValidateUninstallServices(t *testing.T) {
	installed := []string{"web", "web", "db"}
	assert.NoError(t, validateUninstallServices(nil, nil))
	assert.NoError(t, validateUninstallServices([]string{"db", "web"}, installed))
	assert.ErrorContains(t, validateUninstallServices([]string{"web", "runner"}, installed), "runner")
	assert.ErrorContains(t, validateUninstallServices([]string{"web"}, nil), "web")
}

func TestShouldRemoveTempDir(t *testing.T) {
	services := []string{"web"}
	remaining := []string{"db"}
	assert.True(t, shouldRemoveTempDir(true, nil, nil))
	assert.True(t, shouldRemoveTempDir(true, services, nil))
	assert.False(t, shouldRemoveTempDir(true, services, remaining))
	assert.False(t, shouldRemoveTempDir(false, nil, nil))
	assert.False(t, shouldRemoveTempDir(false, services, nil))
	assert.False(t, shouldRemoveTempDir(false, services, remaining))
}
