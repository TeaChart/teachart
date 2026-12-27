// Copyright © 2026 TeaChart Authors

package compose

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

const (
	// schedulerLabel is set by the scheduler script of pkg/convert.
	schedulerLabel = "io.teachart.cronjob.scheduler"
	// jobRunLabel is set by Docker on the runs of Compose jobs.
	jobRunLabel = "com.docker.job.id"
)

type JobOptions struct {
	// Services get new containers for every run.
	Services []string
	// Main are the services whose exit ends the Job. The other services only have to start or complete
	// as the dependencies between them require.
	Main []string
	// Shared are services outside the Job that it depends on. They are recreated only if they changed.
	Shared []string
	// Timeout does not include creating the containers and pulling images. 0 means no limit.
	Timeout       time.Duration
	StopTimeout   *time.Duration
	QuietPull     bool
	AdjustProject func(*types.Project) error
}

// RunJob runs services to completion without touching the other services of the project, and keeps the
// containers. started tells whether any container of the Job started, even if err is not nil.
func (c *Client) RunJob(ctx context.Context, opts JobOptions) (started bool, err error) {
	project, err := c.jobProject(ctx, opts)
	if err != nil {
		return false, err
	}
	if err := c.reuseNetworks(ctx, project); err != nil {
		return false, err
	}
	if err := c.composeService.Create(ctx, project, api.CreateOptions{
		Services:             opts.Services,
		IgnoreOrphans:        true,
		Recreate:             api.RecreateForce,
		RecreateDependencies: api.RecreateDiverged,
		Timeout:              opts.StopTimeout,
		QuietPull:            opts.QuietPull,
	}); err != nil {
		return false, err
	}

	runCtx, cancel := ctx, func() {}
	if opts.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
	}
	defer cancel()
	err = c.composeService.Start(runCtx, project.Name, api.StartOptions{Project: project, Services: project.ServiceNames()})
	started = c.anyStarted(context.WithoutCancel(ctx), project.Name, opts.Services)
	if err == nil {
		err = c.waitForExit(runCtx, project, opts.Main)
	}
	// Compose may return nil or an unrelated error once the context is done.
	switch {
	case ctx.Err() != nil:
		err = fmt.Errorf("interrupted: %w", ctx.Err())
	case runCtx.Err() != nil:
		err = fmt.Errorf("not finished after %s: %w", opts.Timeout, runCtx.Err())
	}
	if err == nil {
		return started, nil
	}
	if stopErr := c.composeService.Stop(context.WithoutCancel(ctx), project.Name, api.StopOptions{
		Project:  project,
		Services: opts.Services,
		Timeout:  opts.StopTimeout,
	}); stopErr != nil {
		err = errors.Join(err, fmt.Errorf("stop containers: %w", stopErr))
	}
	return started, err
}

func (c *Client) jobProject(ctx context.Context, opts JobOptions) (*types.Project, error) {
	projectOptions := *c.ProjectOptions
	projectOptions.Profiles = []string{"*"}
	project, _, err := projectOptions.ToProject(ctx, c.dockerCli, c.composeService, nil, skipUnsupportedAttributesWarning,
		cli.WithResolvedPaths(true), cli.WithDiscardEnvFile)
	if err != nil {
		return nil, err
	}
	return SelectJob(project, opts)
}

// SelectJob expects a project with all profiles enabled.
func SelectJob(project *types.Project, opts JobOptions) (*types.Project, error) {
	if opts.AdjustProject != nil {
		if err := opts.AdjustProject(project); err != nil {
			return nil, err
		}
	}
	selected, err := project.WithSelectedServices(slices.Concat(opts.Services, opts.Shared), types.IgnoreDependencies)
	if err != nil {
		return nil, err
	}
	return selected.WithoutUnnecessaryResources(), nil
}

// reuseNetworks makes Compose attach the Job to the networks that exist already. A changed configuration
// would otherwise make Compose recreate a network that running containers still use.
func (c *Client) reuseNetworks(ctx context.Context, project *types.Project) error {
	for key, desired := range project.Networks {
		if desired.External {
			continue
		}
		live, err := c.liveNetwork(ctx, project.Name, key, desired.Name)
		if err != nil {
			return err
		}
		if live == nil {
			continue
		}
		project.Networks[key] = types.NetworkConfig{Name: live.Name, External: true}
		dropUnavailableAddresses(project, key, *live)
	}
	return nil
}

// liveNetwork returns nil if the project has no such network yet.
func (c *Client) liveNetwork(ctx context.Context, projectName, key, name string) (*network.Inspect, error) {
	found, err := c.dockerCli.Client().NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", api.ProjectLabel+"="+projectName, api.NetworkLabel+"="+key),
	})
	if err != nil {
		return nil, fmt.Errorf("list networks: %w", err)
	}
	if len(found.Items) == 0 {
		return nil, nil
	}
	// Compose prefers the same name, then the first in this order.
	slices.SortFunc(found.Items, func(a, b network.Summary) int { return strings.Compare(a.Name, b.Name) })
	live := found.Items[0]
	if i := slices.IndexFunc(found.Items, func(n network.Summary) bool { return n.Name == name }); i >= 0 {
		live = found.Items[i]
	}
	inspected, err := c.dockerCli.Client().NetworkInspect(ctx, live.ID, client.NetworkInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect network %s: %w", live.Name, err)
	}
	return &inspected.Network, nil
}

func (c *Client) releaseNetworks(ctx context.Context, project *types.Project, opts UpOptions) error {
	holders, err := c.networkHolders(ctx, project, opts)
	if err != nil {
		return err
	}
	var stopOptions client.ContainerStopOptions
	if opts.Create.Timeout != nil {
		seconds := int(opts.Create.Timeout.Seconds())
		stopOptions.Timeout = &seconds
	}
	for _, ctr := range holders {
		logrus.Warnf("stopping container %s, because a network it uses has changed and must be recreated", nameOf(ctr))
		if _, err := c.dockerCli.Client().ContainerStop(ctx, ctr.ID, stopOptions); err != nil {
			return fmt.Errorf("stop container %s: %w", nameOf(ctr), err)
		}
	}
	return nil
}

// networkHolders returns the containers to stop before Up, because Compose does not detach them from a
// network that it recreates. It fails if such a container must be kept.
func (c *Client) networkHolders(ctx context.Context, project *types.Project, opts UpOptions) ([]container.Summary, error) {
	var holders []container.Summary
	for key, desired := range project.Networks {
		if desired.External {
			continue
		}
		live, err := c.liveNetwork(ctx, project.Name, key, desired.Name)
		if err != nil {
			return nil, err
		}
		// Compose does not have to remove the old network if the name changed.
		if live == nil || live.Name != desired.Name || !networkChanged(desired, live) {
			continue
		}
		containers, err := c.projectContainers(ctx, project.Name)
		if err != nil {
			return nil, err
		}
		// Compose keeps a network that containers outside the service selection use.
		if slices.ContainsFunc(containers, func(ctr container.Summary) bool {
			_, uses := project.DisabledServices[serviceOf(ctr)].Networks[key]
			return uses && !isOneOff(ctr) && ctr.Labels[api.HookLabel] == ""
		}) {
			continue
		}
		var kept []string
		var runs []container.Summary
		stopping := map[string]bool{}
		for _, ctr := range containers {
			if _, attached := live.Containers[ctr.ID]; !attached {
				continue
			}
			name := serviceOf(ctr)
			service, enabled := project.Services[name]
			_, uses := service.Networks[key]
			_, unselected := project.DisabledServices[name]
			_, jobRun := ctr.Labels[jobRunLabel]
			switch {
			case isOneOff(ctr), jobRun && !enabled && !unselected:
				runs = append(runs, ctr)
			case uses:
				stopping[name] = true
			case enabled, slices.Contains(opts.Disabled, name), !unselected && opts.Create.RemoveOrphans:
				holders = append(holders, ctr)
				stopping[name] = true
			default:
				kept = append(kept, nameOf(ctr))
			}
		}
		for _, ctr := range runs {
			// The scheduler of a CronJob removes its tasks when it stops.
			if !stopping[ctr.Labels[schedulerLabel]] {
				kept = append(kept, nameOf(ctr))
			}
		}
		if len(kept) > 0 {
			return nil, fmt.Errorf("network %s has changed and must be recreated, but these containers still use it: %s. Stop them first, or use --remove-orphans to remove containers of services that no longer exist",
				live.Name, strings.Join(kept, ", "))
		}
	}
	return holders, nil
}

// projectContainers does not use Ps, which inspects every container and fails if one is removed meanwhile,
// as the finished tasks of CronJobs are.
func (c *Client) projectContainers(ctx context.Context, projectName string) ([]container.Summary, error) {
	list, err := c.dockerCli.Client().ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", api.ProjectLabel+"="+strings.ToLower(projectName), api.ConfigHashLabel),
	})
	if err != nil {
		return nil, fmt.Errorf("list containers for project %q: %w", projectName, err)
	}
	return list.Items, nil
}

func serviceOf(ctr container.Summary) string { return ctr.Labels[api.ServiceLabel] }

func nameOf(ctr container.Summary) string {
	if len(ctr.Names) == 0 {
		return ctr.ID
	}
	return strings.TrimPrefix(ctr.Names[0], "/")
}

func isOneOff(ctr container.Summary) bool {
	value, ok := ctr.Labels[api.OneoffLabel]
	return ok && value != "False"
}

// networkChanged repeats the check of Compose, whose hash function is internal.
func networkChanged(desired types.NetworkConfig, live *network.Inspect) bool {
	recorded := live.Labels[api.ConfigHashLabel]
	data, err := json.Marshal(&desired)
	return err == nil && recorded != "" && recorded != fmt.Sprintf("%x", sha256.Sum256(data))
}

func dropUnavailableAddresses(project *types.Project, key string, live network.Inspect) {
	for name, service := range project.Services {
		config := service.Networks[key]
		if config == nil || config.Ipv4Address == "" {
			continue
		}
		addr, err := netip.ParseAddr(config.Ipv4Address)
		if err == nil && addressAvailable(addr, live) {
			continue
		}
		logrus.Warnf("service %s runs without its fixed address %s, which is not available in the existing network %s", name, config.Ipv4Address, live.Name)
		config.Ipv4Address = ""
	}
}

func addressAvailable(addr netip.Addr, live network.Inspect) bool {
	for _, endpoint := range live.Containers {
		if endpoint.IPv4Address.Addr() == addr {
			return false
		}
	}
	return slices.ContainsFunc(live.IPAM.Config, func(c network.IPAMConfig) bool {
		return c.Subnet.Contains(addr) && c.Gateway != addr
	})
}

func (c *Client) jobContainers(ctx context.Context, projectName string, services []string) ([]container.Summary, error) {
	containers, err := c.projectContainers(ctx, projectName)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(containers, func(ctr container.Summary) bool {
		return isOneOff(ctr) || !slices.Contains(services, serviceOf(ctr))
	}), nil
}

// anyStarted assumes that a container started if the containers cannot be listed.
func (c *Client) anyStarted(ctx context.Context, projectName string, services []string) bool {
	containers, err := c.jobContainers(ctx, projectName, services)
	return err != nil || slices.ContainsFunc(containers, func(ctr container.Summary) bool {
		return ctr.State != container.StateCreated
	})
}

func (c *Client) waitForExit(ctx context.Context, project *types.Project, services []string) error {
	containers, err := c.jobContainers(ctx, project.Name, services)
	if err != nil {
		return err
	}
	for _, name := range services {
		service, found := project.Services[name], 0
		for _, ctr := range containers {
			if serviceOf(ctr) == name {
				found++
			}
		}
		if found < service.GetScale() {
			return fmt.Errorf("service %q has %d of %d containers", name, found, service.GetScale())
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(containers))
	for _, ctr := range containers {
		go func() { results <- c.waitContainer(ctx, ctr) }()
	}
	for range containers {
		if err := <-results; err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) waitContainer(ctx context.Context, ctr container.Summary) error {
	wait := c.dockerCli.Client().ContainerWait(ctx, ctr.ID, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		return err
	case result := <-wait.Result:
		if result.Error != nil {
			return errors.New(result.Error.Message)
		}
		if result.StatusCode != 0 {
			return fmt.Errorf("service %q exited with code %d", serviceOf(ctr), result.StatusCode)
		}
		return nil
	}
}

// disableServices keeps services out of an Up without making their containers orphans. Selected services
// no longer wait for them.
func disableServices(project *types.Project, names []string) {
	*project = *project.WithServicesDisabled(names...)
	for _, name := range names {
		if service, ok := project.DisabledServices[name]; ok {
			// Compose does not apply changes to a network or volume that a disabled service with a container uses.
			service.Networks, service.Volumes = nil, nil
			project.DisabledServices[name] = service
		}
	}
}
