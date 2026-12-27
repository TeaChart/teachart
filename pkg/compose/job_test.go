// Copyright © 2026 TeaChart Authors

package compose

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	docker_cmd "github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jobCompose loads a project with a Job of two services and records what happens to them.
type jobCompose struct {
	api.Compose
	created *types.Project
	options api.CreateOptions
	stopped []string
	state   string
	onStart func()

	networkHash   string
	oneOff        bool
	containers    []map[string]any
	onList        func()
	listQuery     url.Values
	listed        int
	engineStopped []string
}

func (f *jobCompose) LoadProject(_ context.Context, opts api.ProjectLoadOptions) (*types.Project, error) {
	service := func(name string, dependencies ...string) types.ServiceConfig {
		s := types.ServiceConfig{Name: name, DependsOn: types.DependsOnConfig{}}
		s.Networks = map[string]*types.ServiceNetworkConfig{"default": {Ipv4Address: "10.213.255.254"}}
		for _, dependency := range dependencies {
			s.DependsOn[dependency] = types.ServiceDependency{Condition: types.ServiceConditionCompletedSuccessfully, Required: true}
		}
		return s
	}
	if strings.Join(opts.Profiles, ",") != "*" || len(opts.Services) > 0 {
		return nil, assert.AnError
	}
	return &types.Project{
		Name:     "demo",
		Networks: types.Networks{"default": {Name: "demo_default"}},
		Services: types.Services{"web": service("web", "job"), "job": service("job", "prepare", "web"), "prepare": service("prepare")},
	}, nil
}

func (f *jobCompose) Create(_ context.Context, project *types.Project, opts api.CreateOptions) error {
	f.created, f.options = project, opts
	return nil
}

func (f *jobCompose) Start(context.Context, string, api.StartOptions) error {
	if f.onStart != nil {
		f.onStart()
	}
	return nil
}

func (f *jobCompose) Stop(ctx context.Context, _ string, opts api.StopOptions) error {
	f.stopped = opts.Services
	return ctx.Err()
}

func (f *jobCompose) list() []map[string]any {
	oneOff := "False"
	if f.oneOff {
		oneOff = "True"
	}
	if f.containers != nil {
		return f.containers
	}
	return []map[string]any{
		{"Id": "web1", "State": "running", "Labels": map[string]string{api.ServiceLabel: "web", api.OneoffLabel: "False"}},
		{"Id": "job1", "Names": []string{"/demo-job-1"}, "State": f.state, "Labels": map[string]string{api.ServiceLabel: "job", api.OneoffLabel: oneOff}},
	}
}

// newJobClient returns a client whose engine has one network and answers a container wait with exitCode,
// or never if it is negative.
func newJobClient(t *testing.T, fake *jobCompose, networkName string, exitCode int) *Client {
	t.Helper()
	done := make(chan struct{})
	attached := map[string]any{"web1": map[string]any{}, "job1": map[string]any{}}
	for _, ctr := range fake.containers {
		attached[ctr["Id"].(string)] = map[string]any{}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		live := map[string]any{
			"Name": networkName, "Id": "net1", "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "172.18.0.0/16"}}},
			"Labels":     map[string]string{api.ConfigHashLabel: fake.networkHash},
			"Containers": attached,
		}
		var reply any
		switch {
		case strings.HasSuffix(r.URL.Path, "/stop"):
			fake.engineStopped = append(fake.engineStopped, strings.Split(r.URL.Path, "/")[3]+" "+r.URL.Query().Get("t"))
			w.WriteHeader(http.StatusNoContent)
			return
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			fake.listed++
			fake.listQuery = r.URL.Query()
			if fake.onList != nil {
				fake.onList()
			}
			reply = fake.list()
		case strings.HasSuffix(r.URL.Path, "/containers/job1/json"):
			reply = map[string]any{"Id": "job1", "State": map[string]any{"Status": "exited", "ExitCode": 3}}
		case strings.HasSuffix(r.URL.Path, "/containers/broken1/json"):
			http.Error(w, `{"message": "broken"}`, http.StatusInternalServerError)
			return
		case strings.HasSuffix(r.URL.Path, "/networks"):
			reply = []any{live}
		case strings.HasSuffix(r.URL.Path, "/networks/net1"):
			reply = live
		case strings.HasSuffix(r.URL.Path, "/containers/job1/wait"):
			if exitCode < 0 {
				select {
				case <-r.Context().Done():
				case <-done:
				}
				return
			}
			reply = map[string]any{"StatusCode": exitCode}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(done) })
	engine, err := client.New(client.WithHost("tcp://"+server.Listener.Addr().String()), client.WithAPIVersion("1.50"))
	require.NoError(t, err)
	cli, err := docker_cmd.NewDockerCli(docker_cmd.WithAPIClient(engine))
	require.NoError(t, err)
	require.NoError(t, cli.Initialize(flags.NewClientOptions()))
	return &Client{
		ProjectOptions: &compose_cmd.ProjectOptions{ProjectName: "demo", Offline: true},
		dockerCli:      cli,
		composeService: fake,
		services:       []string{"web"},
	}
}

var testJob = JobOptions{Services: []string{"job", "prepare"}, Main: []string{"job"}}

func TestRunJob(t *testing.T) {
	fake := &jobCompose{state: "exited"}
	started, err := newJobClient(t, fake, "old_default", 0).RunJob(t.Context(), testJob)
	require.NoError(t, err)
	assert.True(t, started)
	assert.Empty(t, fake.stopped)

	assert.ElementsMatch(t, []string{"job", "prepare"}, fake.created.ServiceNames())
	assert.Contains(t, fake.created.DisabledServices, "web")
	job := fake.created.Services["job"]
	assert.Contains(t, job.DependsOn, "prepare")
	assert.NotContains(t, job.DependsOn, "web")
	assert.Empty(t, job.Networks["default"].Ipv4Address, "the live subnet does not have the address")
	assert.Equal(t, types.NetworkConfig{Name: "old_default", External: true}, fake.created.Networks["default"])
	assert.Equal(t, api.RecreateForce, fake.options.Recreate)
	assert.False(t, fake.options.RemoveOrphans)

	fake = &jobCompose{state: "exited"}
	started, err = newJobClient(t, fake, "demo_default", 7).RunJob(t.Context(), testJob)
	require.EqualError(t, err, `service "job" exited with code 7`)
	assert.True(t, started)
	assert.Equal(t, testJob.Services, fake.stopped)
}

func TestRunJobStops(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		fake := &jobCompose{state: "running"}
		opts := testJob
		opts.Timeout = 50 * time.Millisecond
		started, err := newJobClient(t, fake, "demo_default", -1).RunJob(t.Context(), opts)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorContains(t, err, "not finished after 50ms")
		assert.True(t, started)
		assert.Equal(t, testJob.Services, fake.stopped)
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		fake := &jobCompose{state: "created", onStart: cancel}
		started, err := newJobClient(t, fake, "demo_default", -1).RunJob(ctx, testJob)
		require.ErrorIs(t, err, context.Canceled)
		assert.False(t, started)
		assert.Equal(t, testJob.Services, fake.stopped)
		assert.NotContains(t, err.Error(), "stop containers")
	})
}

func TestDisableServices(t *testing.T) {
	project, err := (&jobCompose{}).LoadProject(t.Context(), api.ProjectLoadOptions{Profiles: []string{"*"}})
	require.NoError(t, err)
	disableServices(project, []string{"job", "prepare"})
	assert.Equal(t, []string{"web"}, project.ServiceNames())
	assert.Empty(t, project.Services["web"].DependsOn)
	assert.Contains(t, project.DisabledServices, "prepare")
	assert.Empty(t, project.DisabledServices["job"].Networks)
}

func TestReleaseNetworks(t *testing.T) {
	timeout := 3 * time.Second
	for name, tc := range map[string]struct {
		hash          string
		network       string
		unselected    bool
		orphan        bool
		removeOrphans bool
		oneOff        bool
		stops, fails  bool
	}{
		"changed":                             {hash: "old", stops: true},
		"unknown configuration":               {},
		"renamed network":                     {hash: "old", network: "old_default"},
		"kept for a service not in selection": {hash: "old", unselected: true},
		"removed orphan":                      {hash: "old", orphan: true, removeOrphans: true, stops: true},
		"kept orphan":                         {hash: "old", orphan: true, fails: true},
		"kept orphan of an unchanged network": {orphan: true},
		"running one-off":                     {hash: "old", oneOff: true, removeOrphans: true, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &jobCompose{state: "running", networkHash: tc.hash, oneOff: tc.oneOff}
			c := newJobClient(t, fake, cmp.Or(tc.network, "demo_default"), 0)
			project, err := fake.LoadProject(t.Context(), api.ProjectLoadOptions{Profiles: []string{"*"}})
			require.NoError(t, err)
			if tc.unselected {
				project = project.WithServicesDisabled("web")
			}
			opts := UpOptions{Create: api.CreateOptions{Timeout: &timeout, RemoveOrphans: tc.removeOrphans}, Disabled: []string{"job", "prepare"}}
			if tc.orphan {
				delete(project.Services, "job")
				opts.Disabled = nil
			}
			disableServices(project, opts.Disabled)
			err = c.releaseNetworks(t.Context(), project, opts)
			if tc.fails {
				require.ErrorContains(t, err, "these containers still use it: demo-job-1. ")
			} else {
				require.NoError(t, err)
			}
			if tc.stops {
				assert.Equal(t, []string{"job1 3"}, fake.engineStopped)
			} else {
				assert.Empty(t, fake.engineStopped)
			}
		})
	}
}

func TestNetworkHoldersOfRuns(t *testing.T) {
	ctr := func(id, service string, labels ...string) map[string]any {
		all := map[string]string{api.ServiceLabel: service, api.OneoffLabel: "False"}
		for i := 0; i < len(labels); i += 2 {
			all[labels[i]] = labels[i+1]
		}
		return map[string]any{"Id": id, "Names": []string{"/" + id}, "State": "running", "Labels": all}
	}
	web, scheduler, proxy := ctr("web", "web"), ctr("scheduler", "scheduler"), ctr("proxy", "proxy")
	task := ctr("task", "task", api.OneoffLabel, "True", schedulerLabel, "scheduler")
	manual := ctr("manual", "task", api.OneoffLabel, "True")
	jobRun := ctr("job-run", "job", jobRunLabel, "1")

	for name, tc := range map[string]struct {
		containers []map[string]any
		// removed lists enabled services that are not in the new version.
		removed []string
		// moved is an enabled service that leaves the network.
		moved string
		want  []string
		kept  string
	}{
		"task of an enabled scheduler":        {containers: []map[string]any{task, web, scheduler, proxy}, want: []string{"proxy"}},
		"task of a removed scheduler":         {containers: []map[string]any{task, web, scheduler}, removed: []string{"scheduler"}, want: []string{"scheduler"}},
		"task without a running scheduler":    {containers: []map[string]any{task, web}, kept: "task"},
		"manual run":                          {containers: []map[string]any{web, scheduler, proxy, manual, task}, kept: "manual"},
		"container of an unselected service":  {containers: []map[string]any{ctr("other", "task"), web, proxy}},
		"pre_start hook of an unselected one": {containers: []map[string]any{ctr("hook", "task", api.HookLabel, "pre_start"), proxy}, kept: "hook"},
		"run of a Compose job":                {containers: []map[string]any{web, jobRun}, kept: "job-run"},
		"service that leaves the network":     {containers: []map[string]any{web, scheduler}, moved: "web", want: []string{"web"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &jobCompose{networkHash: "old", containers: tc.containers}
			service := func(name string) types.ServiceConfig {
				s := types.ServiceConfig{Name: name}
				if name != tc.moved {
					s.Networks = map[string]*types.ServiceNetworkConfig{"default": nil}
				}
				return s
			}
			project := &types.Project{
				Name:             "demo",
				Networks:         types.Networks{"default": {Name: "demo_default"}},
				Services:         types.Services{"web": service("web"), "scheduler": service("scheduler"), "proxy": service("proxy")},
				DisabledServices: types.Services{"task": service("task")},
			}
			for _, name := range tc.removed {
				delete(project.Services, name)
			}
			opts := UpOptions{Create: api.CreateOptions{RemoveOrphans: true}, Disabled: []string{"proxy"}}
			require.NoError(t, PrepareUp(project, opts))
			holders, err := newJobClient(t, fake, "demo_default", 0).networkHolders(t.Context(), project, opts)
			if tc.kept != "" {
				require.ErrorContains(t, err, "these containers still use it: "+tc.kept+". ")
				return
			}
			require.NoError(t, err)
			var names []string
			for _, holder := range holders {
				names = append(names, nameOf(holder))
			}
			assert.Equal(t, tc.want, names)
		})
	}
}

func TestContainerVanishes(t *testing.T) {
	// The engine lists the task, but answers every other request about it with "not found".
	fake := &jobCompose{containers: []map[string]any{listedContainer("task1", "task", "True"), listedContainer("job1", "job", "False")}}
	c := realCompose(t, newJobClient(t, fake, "demo_default", 0))

	project := &types.Project{
		Name:     "demo",
		Networks: types.Networks{"default": {Name: "demo_default"}},
		Services: types.Services{"job": {Name: "job", Networks: map[string]*types.ServiceNetworkConfig{"default": nil}}},
	}
	require.NoError(t, c.waitForExit(t.Context(), project, []string{"job"}))
	fake.networkHash, fake.listed = "", 0
	_, err := c.networkHolders(t.Context(), project, UpOptions{})
	require.NoError(t, err)
	assert.Zero(t, fake.listed, "the network did not change")
	fake.networkHash = "old"
	_, err = c.networkHolders(t.Context(), project, UpOptions{})
	require.ErrorContains(t, err, "still use it: task1. ")

	fake.containers = append(fake.containers, listedContainer("job2", "job", "False"))
	require.Error(t, c.waitForExit(t.Context(), project, []string{"job"}), "a container of the Job is gone")
	fake.containers = fake.containers[:1]
	require.EqualError(t, c.waitForExit(t.Context(), project, []string{"job"}), `service "job" has 0 of 1 containers`)
}
