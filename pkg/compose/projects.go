// Copyright © 2024 TeaChart Authors

package compose

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	LabelManaged      = "io.teachart.managed"
	LabelChart        = "io.teachart.chart"
	LabelChartVersion = "io.teachart.chart-version"
)

func AddTeachartLabels(project *types.Project, chartName, chartVersion string) {
	for name, service := range project.Services {
		if service.Labels == nil {
			service.Labels = types.Labels{}
		}
		service.Labels[LabelManaged] = "true"
		service.Labels[LabelChart] = chartName
		service.Labels[LabelChartVersion] = chartVersion
		project.Services[name] = service
	}
}

// Ps lists again if a container is removed before Compose inspects it, like the finished task of a CronJob.
func (c *Client) Ps(ctx context.Context, projectName string, all bool) ([]api.ContainerSummary, error) {
	for attempt := 1; ; attempt++ {
		containers, err := c.composeService.Ps(ctx, projectName, api.PsOptions{All: all})
		if attempt == 5 || !errdefs.IsNotFound(err) {
			return containers, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type ProjectSummary struct {
	Name         string
	Chart        string
	ChartVersion string
	Status       string
}

func (c *Client) List(ctx context.Context) ([]ProjectSummary, error) {
	result, err := c.dockerCli.Client().ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", LabelManaged+"=true"),
	})
	if err != nil {
		return nil, err
	}
	return groupProjects(result.Items), nil
}

func groupProjects(containers []container.Summary) []ProjectSummary {
	groups := make(map[string][]container.Summary)
	for _, ctr := range containers {
		name := ctr.Labels[api.ProjectLabel]
		if name != "" && ctr.Labels[LabelManaged] == "true" {
			groups[name] = append(groups[name], ctr)
		}
	}

	projects := make([]ProjectSummary, 0, len(groups))
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		group := groups[name]
		newest := group[0]
		counts := make(map[string]int)
		for _, ctr := range group {
			if ctr.Created > newest.Created || (ctr.Created == newest.Created && ctr.ID > newest.ID) {
				newest = ctr
			}
			counts[string(ctr.State)]++
		}
		var states []string
		for _, state := range slices.Sorted(maps.Keys(counts)) {
			states = append(states, fmt.Sprintf("%s(%d)", state, counts[state]))
		}
		projects = append(projects, ProjectSummary{
			Name:         name,
			Chart:        newest.Labels[LabelChart],
			ChartVersion: newest.Labels[LabelChartVersion],
			Status:       strings.Join(states, ", "),
		})
	}
	return projects
}
