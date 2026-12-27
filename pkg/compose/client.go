// Copyright © 2024 TeaChart Authors

package compose

import (
	"context"
	"fmt"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	docker_cmd "github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/docker/compose/v5/cmd/display"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
)

// Matches compose's unexported skipUnsupportedAttributesWarning constant.
const skipUnsupportedAttributesWarning = 1

type ConfigOptions struct {
	Format              string
	ResolveImageDigests bool
}

type Client struct {
	*compose_cmd.ProjectOptions

	dockerCli      *docker_cmd.DockerCli
	composeService api.Compose
	services       []string
}

// Only Up and Config load Compose files from projectOpts.ConfigPaths.
func NewClient(services []string, projectOpts *compose_cmd.ProjectOptions) (*Client, error) {
	dockerCli, err := docker_cmd.NewDockerCli()
	if err != nil {
		return nil, err
	}
	if err := dockerCli.Initialize(&flags.ClientOptions{
		Context: dockerCli.CurrentContext(),
	}); err != nil {
		return nil, err
	}

	eventProcessor := display.Plain(dockerCli.Err())
	if dockerCli.Err().IsTerminal() {
		eventProcessor = display.Full(dockerCli.Err(), dockerCli.Err(), true)
	}

	composeService, err := compose.NewComposeService(dockerCli, compose.WithEventProcessor(eventProcessor))
	if err != nil {
		return nil, err
	}

	return &Client{
		ProjectOptions: projectOpts,
		dockerCli:      dockerCli,
		composeService: composeService,
		services:       services,
	}, nil
}

func (c *Client) toProject(ctx context.Context, pofs []cli.ProjectOptionsFn) (*types.Project, error) {
	project, _, err := c.ToProject(ctx, c.dockerCli, c.composeService, c.services, skipUnsupportedAttributesWarning, pofs...)
	return project, err
}

type UpOptions struct {
	Create        api.CreateOptions
	Start         api.StartOptions
	NoStart       bool
	// Disabled services do not start, and the selected services do not wait for them.
	Disabled      []string
	AdjustProject func(*types.Project) error
}

// CheckUp reports the errors that Up would find while loading the project. It reads configPaths
// instead of the files of the project and changes nothing.
func (c *Client) CheckUp(ctx context.Context, configPaths []string, opts UpOptions) error {
	projectOptions := *c.ProjectOptions
	projectOptions.ConfigPaths = configPaths
	check := *c
	check.ProjectOptions = &projectOptions
	project, err := check.toProject(ctx, []cli.ProjectOptionsFn{
		cli.WithResolvedPaths(true),
		cli.WithDiscardEnvFile,
	})
	if err != nil {
		return err
	}
	return PrepareUp(project, opts)
}

func (c *Client) Up(ctx context.Context, opts UpOptions) error {
	project, err := c.toProject(ctx, []cli.ProjectOptionsFn{
		cli.WithResolvedPaths(true),
		cli.WithDiscardEnvFile,
	})
	if err != nil {
		return err
	}

	return c.upProject(ctx, project, opts)
}

func PrepareUp(project *types.Project, opts UpOptions) error {
	if len(opts.Disabled) > 0 {
		disableServices(project, opts.Disabled)
	}
	if opts.AdjustProject != nil {
		return opts.AdjustProject(project)
	}
	return nil
}

func (c *Client) upProject(ctx context.Context, project *types.Project, opts UpOptions) error {
	if err := PrepareUp(project, opts); err != nil {
		return err
	}
	if err := c.releaseNetworks(ctx, project, opts.Disabled, opts.Create.Timeout); err != nil {
		return err
	}
	opts.Create.Services = c.services
	if opts.NoStart {
		return c.composeService.Create(ctx, project, opts.Create)
	}
	opts.Start.Project = project
	opts.Start.Services = c.services
	return c.composeService.Up(ctx, project, api.UpOptions{
		Create: opts.Create,
		Start:  opts.Start,
	})
}

func (c *Client) ContainerServices(ctx context.Context, includeOneOff bool) ([]string, error) {
	containers, err := c.Ps(ctx, c.ProjectName, true)
	if err != nil {
		return nil, fmt.Errorf("list containers for project %q: %w", c.ProjectName, err)
	}
	services := make([]string, 0, len(containers))
	for _, container := range containers {
		if !includeOneOff && container.Labels[api.OneoffLabel] != "False" {
			continue
		}
		services = append(services, container.Service)
	}
	return services, nil
}

func (c *Client) Down(ctx context.Context, downOpts api.DownOptions) error {
	downOpts.Services = c.services
	return c.composeService.Down(ctx, c.ProjectName, downOpts)
}

func (c *Client) Config(ctx context.Context, pofs []cli.ProjectOptionsFn, configOpts ConfigOptions) ([]byte, error) {
	project, err := c.toProject(ctx, []cli.ProjectOptionsFn{
		cli.WithResolvedPaths(true),
		cli.WithDiscardEnvFile,
	})
	if err != nil {
		return nil, err
	}
	if configOpts.ResolveImageDigests {
		project, err = project.WithImagesResolved(compose.ImageDigestResolver(ctx, c.dockerCli.ConfigFile(), c.dockerCli.Client()))
		if err != nil {
			return nil, err
		}
	}
	switch configOpts.Format {
	case "json":
		return project.MarshalJSON()
	case "yaml":
		return project.MarshalYAML()
	default:
		return nil, fmt.Errorf("unsupported format %q", configOpts.Format)
	}
}
