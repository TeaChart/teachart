package compose

import (
	"context"
	"errors"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingCompose struct {
	api.Compose
	calls []string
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
