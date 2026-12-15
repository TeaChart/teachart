// Copyright © 2024 TeaChart Authors

package compose

import (
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"
)

func TestGroupProjects(t *testing.T) {
	labels := func(project, version string) map[string]string {
		return map[string]string{
			api.ProjectLabel:  project,
			LabelManaged:      "true",
			LabelChart:        "gitea",
			LabelChartVersion: version,
		}
	}
	unmanaged := []container.Summary{
		{Labels: map[string]string{api.ProjectLabel: "other"}},
		{Labels: map[string]string{api.ProjectLabel: "demo", LabelManaged: "false"}},
		{Labels: labels("", "1")},
	}
	require.Empty(t, groupProjects(nil))
	require.Empty(t, groupProjects(unmanaged))
	containers := append(unmanaged,
		container.Summary{Labels: labels("stopped", "1"), State: "exited"},
		container.Summary{Labels: labels("demo", "1"), State: "running", Created: 1},
		container.Summary{Labels: labels("demo", "3"), State: "running", Created: 3},
		container.Summary{Labels: labels("demo", "2"), State: "exited", Created: 2},
	)
	require.Equal(t, []ProjectSummary{
		{Name: "demo", Chart: "gitea", ChartVersion: "3", Status: "exited(1), running(2)"},
		{Name: "stopped", Chart: "gitea", ChartVersion: "1", Status: "exited(1)"},
	}, groupProjects(containers))
}

func TestAddTeachartLabels(t *testing.T) {
	project := &types.Project{Services: types.Services{
		"db":  {},
		"web": {Labels: types.Labels{"custom": "keep", LabelManaged: "false"}},
	}}
	AddTeachartLabels(project, "demo", "1.2.3")
	for _, service := range project.Services {
		require.Equal(t, "true", service.Labels["io.teachart.managed"])
		require.Equal(t, "demo", service.Labels["io.teachart.chart"])
		require.Equal(t, "1.2.3", service.Labels["io.teachart.chart-version"])
	}
	require.Equal(t, "keep", project.Services["web"].Labels["custom"])
}
