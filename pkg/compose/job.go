// Copyright © 2026 TeaChart Authors

package compose

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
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
		found, err := c.dockerCli.Client().NetworkList(ctx, client.NetworkListOptions{
			Filters: make(client.Filters).Add("label", api.ProjectLabel+"="+project.Name, api.NetworkLabel+"="+key),
		})
		if err != nil {
			return fmt.Errorf("list networks: %w", err)
		}
		if len(found.Items) == 0 {
			continue
		}
		live := found.Items[0]
		if i := slices.IndexFunc(found.Items, func(n network.Summary) bool { return n.Name == desired.Name }); i >= 0 {
			live = found.Items[i]
		}
		inspected, err := c.dockerCli.Client().NetworkInspect(ctx, live.ID, client.NetworkInspectOptions{})
		if err != nil {
			return fmt.Errorf("inspect network %s: %w", live.Name, err)
		}
		project.Networks[key] = types.NetworkConfig{Name: live.Name, External: true}
		dropUnavailableAddresses(project, key, inspected.Network)
	}
	return nil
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

func (c *Client) jobContainers(ctx context.Context, projectName string, services []string) ([]api.ContainerSummary, error) {
	containers, err := c.Ps(ctx, projectName, true)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(containers, func(ctr api.ContainerSummary) bool {
		return ctr.Labels[api.OneoffLabel] != "False" || !slices.Contains(services, ctr.Service)
	}), nil
}

// anyStarted assumes that a container started if the containers cannot be listed.
func (c *Client) anyStarted(ctx context.Context, projectName string, services []string) bool {
	containers, err := c.jobContainers(ctx, projectName, services)
	return err != nil || slices.ContainsFunc(containers, func(ctr api.ContainerSummary) bool {
		return ctr.State != container.StateCreated
	})
}

func (c *Client) waitForExit(ctx context.Context, project *types.Project, services []string) error {
	containers, err := c.jobContainers(ctx, project.Name, services)
	if err != nil {
		return err
	}
	for _, name := range services {
		if service := project.Services[name]; service.GetScale() > 0 &&
			!slices.ContainsFunc(containers, func(ctr api.ContainerSummary) bool { return ctr.Service == name }) {
			return fmt.Errorf("service %q has no container", name)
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

func (c *Client) waitContainer(ctx context.Context, ctr api.ContainerSummary) error {
	wait := c.dockerCli.Client().ContainerWait(ctx, ctr.ID, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		return err
	case result := <-wait.Result:
		if result.Error != nil {
			return errors.New(result.Error.Message)
		}
		if result.StatusCode != 0 {
			return fmt.Errorf("service %q exited with code %d", ctr.Service, result.StatusCode)
		}
		return nil
	}
}

// DisableServices keeps services out of an Up without making their containers orphans. Selected services
// no longer wait for them.
func DisableServices(project *types.Project, names []string) {
	*project = *project.WithServicesDisabled(names...)
	for _, name := range names {
		if service, ok := project.DisabledServices[name]; ok {
			// Compose does not apply changes to a network or volume that a disabled service with a container uses.
			service.Networks, service.Volumes = nil, nil
			project.DisabledServices[name] = service
		}
	}
}
