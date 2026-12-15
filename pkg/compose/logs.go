// Copyright © 2024 TeaChart Authors

package compose

import (
	"context"
	"io"

	"github.com/docker/compose/v5/cmd/formatter"
	"github.com/docker/compose/v5/pkg/api"
)

func (c *Client) Logs(ctx context.Context, projectName string, services []string, opts api.LogOptions, out, errOut io.Writer, noColor, noPrefix bool) error {
	opts.Services = services
	consumer := formatter.NewLogConsumer(ctx, out, errOut, !noColor, !noPrefix, false)
	return c.composeService.Logs(ctx, projectName, consumer, opts)
}
