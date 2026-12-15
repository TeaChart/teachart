package compose

import (
	"context"
	"errors"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingCompose struct {
	api.Compose
	calls []string
}

func (r *recordingCompose) Ps(_ context.Context, project string, opts api.PsOptions) ([]api.ContainerSummary, error) {
	if project != "demo" || !opts.All || len(opts.Services) != 0 {
		return nil, errors.New("expected all containers in demo")
	}
	return []api.ContainerSummary{
		{Service: "web", State: "running", Labels: map[string]string{api.OneoffLabel: "False"}},
		{Service: "db", State: "exited", Labels: map[string]string{api.OneoffLabel: "False"}},
		{Service: "runner", State: "running", Labels: map[string]string{api.OneoffLabel: "True"}},
		{Service: "job", State: "exited", Labels: map[string]string{api.OneoffLabel: "True"}},
		{Service: "unlabeled"},
	}, nil
}

func TestContainerServices(t *testing.T) {
	client := &Client{
		ProjectOptions: &compose_cmd.ProjectOptions{ProjectName: "demo"},
		composeService: &recordingCompose{},
		services:       []string{"web", "runner"},
	}
	services, err := client.ContainerServices(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "db"}, services)

	all, err := client.ContainerServices(t.Context(), true)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "db", "runner", "job", "unlabeled"}, all)
}

func TestSelectedServices(t *testing.T) {
	project := &types.Project{Services: types.Services{
		"web": {Name: "web", DependsOn: types.DependsOnConfig{"db": {Required: true}}},
		"db":  {Name: "db"},
		"job": {Name: "job"},
	}}
	_, err := project.WithSelectedServices([]string{"web", "missing"})
	require.ErrorContains(t, err, "missing")
	selected, err := project.WithSelectedServices([]string{"web"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"web", "db"}, selected.ServiceNames())
}

func (r *recordingCompose) Create(_ context.Context, p *types.Project, _ api.CreateOptions) error {
	r.calls = append(r.calls, "create "+p.Name)
	return nil
}

func (r *recordingCompose) Up(_ context.Context, p *types.Project, _ api.UpOptions) error {
	r.calls = append(r.calls, "up "+p.Name)
	return nil
}

func TestUpProject(t *testing.T) {
	service := &recordingCompose{}
	client := &Client{composeService: service}
	opts := UpOptions{AdjustProject: func(p *types.Project) error {
		p.Name = "adjusted"
		return nil
	}}
	require.NoError(t, client.upProject(t.Context(), &types.Project{}, opts))
	opts.NoStart = true
	require.NoError(t, client.upProject(t.Context(), &types.Project{}, opts))
	invalid := errors.New("invalid project")
	opts.AdjustProject = func(*types.Project) error { return invalid }
	assert.ErrorIs(t, client.upProject(t.Context(), &types.Project{}, opts), invalid)
	assert.Equal(t, []string{"up adjusted", "create adjusted"}, service.calls)
}
