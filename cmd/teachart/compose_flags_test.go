package cmd

import (
	"maps"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"github.com/yp05327/teachart/pkg/release"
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

func TestUpgradeFlagErrors(t *testing.T) {
	p := newTestProject(t).installed(teaTestChart(t), "v1")
	err := p.requireUnchanged(newUpgradeCmd, "--set", "message=v2", "--rollback-on-failure", "--no-start")
	assert.EqualError(t, err, "--no-start and --rollback-on-failure cannot be used together")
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
		require.NoError(t, opts.adjustProject(project, nil))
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
	assert.ErrorContains(t, opts.adjustProject(&types.Project{}, nil), `unknown service "web"`)

	identities := map[string]release.ServiceIdentity{"web": {Workload: "team/Deployment/web", Container: "web"}}
	assert.ErrorContains(t, opts.adjustProject(&types.Project{}, identities), `unknown service "web"`)
}

func scaledService(scale int, restart string) types.ServiceConfig {
	service := types.ServiceConfig{Restart: restart, Deploy: &types.DeployConfig{}}
	service.SetScale(scale)
	return service
}

func serviceScales(project *types.Project) map[string]int {
	scales := make(map[string]int, len(project.Services))
	for name, service := range project.Services {
		scales[name] = service.GetScale()
	}
	return scales
}

func TestScaleFollowsPod(t *testing.T) {
	identities := map[string]release.ServiceIdentity{
		"web":               {Workload: "team/Deployment/web", Container: "web"},
		"web-init-migrate":  {Workload: "team/Deployment/web", Container: "migrate", Init: true},
		"web-init-proxy":    {Workload: "team/Deployment/web", Container: "proxy", Init: true},
		"api":               {Workload: "team/Deployment/api", Container: "api"},
		"api-init-migrate":  {Workload: "team/Deployment/api", Container: "migrate", Init: true},
		"api-init-proxy":    {Workload: "team/Deployment/api", Container: "proxy", Init: true},
		"idle-app":          {Workload: "team/Deployment/idle", Container: "app"},
		"idle-worker":       {Workload: "team/Deployment/idle", Container: "worker"},
		"idle-init-migrate": {Workload: "team/Deployment/idle", Container: "migrate", Init: true},
		"idle-init-proxy":   {Workload: "team/Deployment/idle", Container: "proxy", Init: true},
		"pair-app":          {Workload: "team/Deployment/pair", Container: "app"},
		"pair-worker":       {Workload: "team/Deployment/pair", Container: "worker"},
		"pair-init-migrate": {Workload: "team/Deployment/pair", Container: "migrate", Init: true},
		"pair-init-proxy":   {Workload: "team/Deployment/pair", Container: "proxy", Init: true},
		"db-0":              {Workload: "team/StatefulSet/db", Ordinal: new(0), Container: "db"},
		"db-0-init-migrate": {Workload: "team/StatefulSet/db", Ordinal: new(0), Container: "migrate", Init: true},
		"db-0-init-proxy":   {Workload: "team/StatefulSet/db", Ordinal: new(0), Container: "proxy", Init: true},
		"db-1":              {Workload: "team/StatefulSet/db", Ordinal: new(1), Container: "db"},
		"db-1-init-migrate": {Workload: "team/StatefulSet/db", Ordinal: new(1), Container: "migrate", Init: true},
		"db-1-init-proxy":   {Workload: "team/StatefulSet/db", Ordinal: new(1), Container: "proxy", Init: true},
	}
	base := map[string]int{
		"web": 0, "web-init-migrate": 0, "web-init-proxy": 0,
		"api": 2, "api-init-migrate": 1, "api-init-proxy": 2,
		"idle-app": 0, "idle-worker": 0, "idle-init-migrate": 0, "idle-init-proxy": 0,
		"pair-app": 2, "pair-worker": 2, "pair-init-migrate": 1, "pair-init-proxy": 2,
		"db-0": 1, "db-0-init-migrate": 1, "db-0-init-proxy": 1,
		"db-1": 1, "db-1-init-migrate": 1, "db-1-init-proxy": 1,
	}
	newProject := func() *types.Project {
		project := &types.Project{Services: types.Services{}}
		for name, scale := range base {
			restart := types.RestartPolicyAlways
			if identities[name].Container == "migrate" {
				restart = types.RestartPolicyOnFailure
			}
			project.Services[name] = scaledService(scale, restart)
		}
		return project
	}

	for _, tc := range []struct {
		name    string
		args    []string
		changed map[string]int
	}{
		{"no scale", nil, nil},
		{"from 0 to 1", []string{"--scale=web=1"}, map[string]int{"web": 1, "web-init-migrate": 1, "web-init-proxy": 1}},
		{"from 0 to 3", []string{"--scale=web=3"}, map[string]int{"web": 3, "web-init-migrate": 1, "web-init-proxy": 3}},
		{"to 0", []string{"--scale=api=0"}, map[string]int{"api": 0, "api-init-migrate": 0, "api-init-proxy": 0}},
		{"explicit last", []string{"--scale=web=2", "--scale=web-init-migrate=0", "--scale=web-init-proxy=1"}, map[string]int{"web": 2, "web-init-proxy": 1}},
		{"explicit first", []string{"--scale=web-init-proxy=1", "--scale=web-init-migrate=0", "--scale=web=2"}, map[string]int{"web": 2, "web-init-proxy": 1}},
		{"explicit sidecar 0", []string{"--scale=web=1", "--scale=web-init-proxy=0"}, map[string]int{"web": 1, "web-init-migrate": 1}},
		{"explicit init with pod at 0", []string{"--scale=api-init-migrate=1", "--scale=api=0"}, map[string]int{"api": 0, "api-init-proxy": 0}},
		{"only sidecar", []string{"--scale=api-init-proxy=1"}, map[string]int{"api-init-proxy": 1}},
		{"only init", []string{"--scale=web-init-migrate=1"}, map[string]int{"web-init-migrate": 1}},
		{"one of two containers from 0", []string{"--scale=idle-app=2"}, map[string]int{"idle-app": 2, "idle-init-migrate": 1, "idle-init-proxy": 2}},
		{"one of two containers above the other", []string{"--scale=pair-app=3"}, map[string]int{"pair-app": 3, "pair-init-proxy": 3}},
		{"one of two containers below the other", []string{"--scale=pair-app=0"}, map[string]int{"pair-app": 0}},
		{"one ordinal", []string{"--scale=db-0=0"}, map[string]int{"db-0": 0, "db-0-init-migrate": 0, "db-0-init-proxy": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseInstallFlags(t, tc.args)
			require.NoError(t, err)
			project := newProject()
			require.NoError(t, opts.adjustProject(project, identities))
			want := maps.Clone(base)
			maps.Copy(want, tc.changed)
			assert.Equal(t, want, serviceScales(project))
		})
	}

	t.Run("service selection", func(t *testing.T) {
		opts, err := parseInstallFlags(t, []string{"--scale=idle-app=1"})
		require.NoError(t, err)
		project := &types.Project{Services: types.Services{
			"idle-app":        scaledService(0, types.RestartPolicyAlways),
			"idle-init-proxy": scaledService(0, types.RestartPolicyAlways),
		}}
		require.NoError(t, opts.adjustProject(project, identities))
		assert.Equal(t, map[string]int{"idle-app": 1, "idle-init-proxy": 1}, serviceScales(project))

		for scale, arg := range []string{"--scale=pair-app=0", "--scale=pair-app=1"} {
			opts, err := parseInstallFlags(t, []string{arg})
			require.NoError(t, err)
			project := newProject()
			worker := project.Services["pair-worker"]
			delete(project.Services, "pair-worker")
			project.DisabledServices = types.Services{"pair-worker": worker}
			require.NoError(t, opts.adjustProject(project, identities))
			want := maps.Clone(base)
			delete(want, "pair-worker")
			want["pair-app"] = scale
			assert.Equal(t, want, serviceScales(project), arg)
			assert.Equal(t, types.Services{"pair-worker": scaledService(2, types.RestartPolicyAlways)}, project.DisabledServices, arg)
		}
	})
}

func TestScaleChangesOnlyNamedServices(t *testing.T) {
	cronJob := map[string]release.ServiceIdentity{
		"backup":              {Workload: "team/CronJob/backup", Container: "backup"},
		"backup-init-prepare": {Workload: "team/CronJob/backup", Container: "prepare", Init: true},
	}
	for _, tc := range []struct {
		name       string
		identities map[string]release.ServiceIdentity
		scale      string
		want       map[string]int
	}{
		{"no identities", nil, "backup=0", map[string]int{"backup": 0, "backup-init-prepare": 1, "backup-scheduler": 1}},
		{"CronJob scheduler", cronJob, "backup-scheduler=0", map[string]int{"backup": 1, "backup-init-prepare": 1, "backup-scheduler": 0}},
		{"CronJob task", cronJob, "backup=0", map[string]int{"backup": 0, "backup-init-prepare": 1, "backup-scheduler": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseInstallFlags(t, []string{"--scale", tc.scale})
			require.NoError(t, err)
			project := &types.Project{Services: types.Services{
				"backup":              scaledService(1, types.RestartPolicyNo),
				"backup-init-prepare": scaledService(1, types.RestartPolicyNo),
				"backup-scheduler":    scaledService(1, types.RestartPolicyAlways),
			}}
			require.NoError(t, opts.adjustProject(project, tc.identities))
			assert.Equal(t, tc.want, serviceScales(project))
		})
	}
}
