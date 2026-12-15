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

// NewClient returns a new docker compose client
// projectOpts.ConfigPaths should be provided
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
	AdjustProject func(*types.Project) error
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

func (c *Client) upProject(ctx context.Context, project *types.Project, opts UpOptions) error {
	if opts.AdjustProject != nil {
		if err := opts.AdjustProject(project); err != nil {
			return err
		}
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
	containers, err := c.composeService.Ps(ctx, c.ProjectName, api.PsOptions{All: true})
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
