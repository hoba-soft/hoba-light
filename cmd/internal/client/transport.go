// Package client composes the storage transport for both backup entry points.
package client

import (
	"context"

	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/storage"
)

func SelectTransport(c agent.Config) agent.Transport {
	if c.Server != "" {
		return agent.HTTPTransport()
	}
	return agent.Transport{Name: "pipe", Connect: func(ctx context.Context, root string) (*objectapi.Client, string, func() error, error) {
		client, closeStorage, err := storage.OpenEmbedded(ctx, c.Path)
		return client, root, closeStorage, err
	}}
}
