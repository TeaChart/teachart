package compose

import (
	"context"
	"errors"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingCompose struct {
	api.Compose
	calls []string
}

// realCompose makes client list containers like Compose does.
func realCompose(t *testing.T, client *Client) *Client {
	t.Helper()
	service, err := compose.NewComposeService(client.dockerCli)
	require.NoError(t, err)
	client.composeService = service
	return client
}

func listedContainer(id, service, oneOff string) map[string]any {
	labels := map[string]string{api.ServiceLabel: service}
	if oneOff != "" {
		labels[api.OneoffLabel] = oneOff
	}
	return map[string]any{"Id": id, "Names": []string{"/" + id}, "State": "exited", "Labels": labels}
}

func TestContainerServices(t *testing.T) {
	// The engine lists these containers, but answers requests to inspect them with "not found".
	fake := &jobCompose{containers: []map[string]any{
		listedContainer("web1", "web", "False"),
		listedContainer("db1", "db", "False"),
		listedContainer("runner1", "runner", "True"),
		listedContainer("task1", "job", "True"),
		listedContainer("other1", "unlabeled", ""),
	}}
	client := realCompose(t, newJobClient(t, fake, "demo_default", 0))
	client.ProjectOptions = &compose_cmd.ProjectOptions{ProjectName: "Demo"}
	services, err := client.ContainerServices(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "db"}, services)

	all, err := client.ContainerServices(t.Context(), true)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "db", "runner", "job", "unlabeled"}, all)
	assert.Equal(t, "1", fake.listQuery.Get("all"))
	assert.JSONEq(t, `{"label": {"com.docker.compose.project=demo": true, "com.docker.compose.config-hash": true}}`, fake.listQuery.Get("filters"))
}

func TestPsListsAgain(t *testing.T) {
	job := listedContainer("job1", "job", "False")
	for name, tc := range map[string]struct {
		// first is listed before job, at most the given number of times.
		first  string
		times  int
		listed int
		err    string
	}{
		"container vanishes":       {first: "task1", times: 1, listed: 2},
		"never found":              {first: "task1", times: 100, listed: 5, err: "404"},
		"other error of an engine": {first: "broken1", times: 100, listed: 1, err: "broken"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &jobCompose{}
			fake.onList = func() {
				fake.containers = []map[string]any{listedContainer(tc.first, "task", "True"), job}
				if fake.listed > tc.times {
					fake.containers = fake.containers[1:]
				}
			}
			containers, err := realCompose(t, newJobClient(t, fake, "demo_default", 0)).Ps(t.Context(), "demo", true)
			assert.Equal(t, tc.listed, fake.listed)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Len(t, containers, 1)
			assert.Equal(t, "job", containers[0].Service)
			assert.Equal(t, 3, containers[0].ExitCode)
		})
	}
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
