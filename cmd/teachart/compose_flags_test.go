package cmd

import (
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
)

func TestUninstallDownOptions(t *testing.T) {
	t.Setenv("COMPOSE_REMOVE_ORPHANS", "false")
	zero, timeout := time.Duration(0), 7*time.Second
	for _, tc := range []struct {
		args []string
		want api.DownOptions
	}{
		{nil, api.DownOptions{}},
		{[]string{"-t", "0", "--rmi", "local"}, api.DownOptions{Timeout: &zero, Images: api.ImagePruneLocal}},
		{[]string{"--remove-orphans", "-v", "--rmi=all", "--timeout=7"}, api.DownOptions{
			RemoveOrphans: true, Volumes: true, Images: api.ImagePruneAll, Timeout: &timeout,
		}},
	} {
		var opts downOptions
		flags := pflag.NewFlagSet("uninstall", pflag.ContinueOnError)
		addDownFlags(flags, &opts)
		require.NoError(t, flags.Parse(tc.args))
		opts.timeChanged = flags.Changed("timeout")
		assert.Equal(t, tc.want, opts.toDownOptions(), tc.args)
	}
}

func parseInstallFlags(t *testing.T, args []string) (*installOptions, error) {
	t.Helper()
	opts := &installOptions{createOptions: &createOptions{}, startOptions: &startOptions{}}
	flags := pflag.NewFlagSet("install", pflag.ContinueOnError)
	addCreateFlags(flags, opts.createOptions)
	addStartFlags(flags, opts.startOptions)
	require.NoError(t, flags.Parse(args))
	return opts, validateFlags(opts)
}

func TestInstallFlagErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--pull=sometimes"}, `--pull: "sometimes" (expected policy, always, missing, or never)`},
		{[]string{"--pull="}, "--pull"},
		{[]string{"--scale=app"}, "SERVICE=NUM"},
		{[]string{"--scale==2"}, "SERVICE=NUM"},
		{[]string{"--scale=app="}, "non-negative integer"},
		{[]string{"--scale=app=x"}, "non-negative integer"},
		{[]string{"--scale=app=-1"}, "non-negative integer"},
		{[]string{"--scale=app=1.5"}, "non-negative integer"},
		{[]string{"--no-start", "--wait"}, "--no-start and --wait cannot be used together"},
	} {
		_, err := parseInstallFlags(t, tc.args)
		assert.ErrorContains(t, err, tc.want, tc.args)
	}
}

func TestInstallFlagRemoval(t *testing.T) {
	cmd := NewInstallCmd(t.Context(), options.NewGlobalOptions(app.DefaultRepoDir))
	for _, flag := range []string{"--no-color", "--no-log-prefix", "--timestamps", "--no-deps"} {
		assert.ErrorContains(t, cmd.ParseFlags([]string{flag}), "unknown flag: "+flag)
	}
}

func TestInstallProjectOverrides(t *testing.T) {
	for _, pull := range []string{"", "policy", "always", "missing", "never"} {
		args := []string{"--scale", "web=2", "--scale", "jobs=0", "--scale", "web=3"}
		if pull != "" {
			args = append(args, "--pull", pull)
		}
		opts, err := parseInstallFlags(t, args)
		require.NoError(t, err)
		project := &types.Project{Services: types.Services{
			"web":  {PullPolicy: "never", Deploy: &types.DeployConfig{Replicas: new(5)}},
			"jobs": {PullPolicy: "always"},
		}}
		require.NoError(t, opts.adjustProject(project))
		web, jobs := project.Services["web"], project.Services["jobs"]
		assert.Equal(t, 3, web.GetScale())
		assert.Equal(t, 3, *web.Deploy.Replicas)
		assert.Equal(t, 0, jobs.GetScale())
		if pull == "" || pull == "policy" {
			assert.Equal(t, "never", web.PullPolicy)
			assert.Equal(t, "always", jobs.PullPolicy)
		} else {
			assert.Equal(t, pull, web.PullPolicy)
			assert.Equal(t, pull, jobs.PullPolicy)
		}
	}
}

func TestInstallUnknownService(t *testing.T) {
	opts, err := parseInstallFlags(t, []string{"--scale=web=2"})
	require.NoError(t, err)
	assert.ErrorContains(t, opts.adjustProject(&types.Project{}), `unknown service "web"`)
}
