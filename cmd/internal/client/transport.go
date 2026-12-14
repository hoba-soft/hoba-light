// Package client composes the storage transport for both backup entry points.
package client

import (
	"context"

	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/storage"
)

func SelectTransport(endpoint string) (agent.Transport, error) {
	address, err := objectapi.StorageURL(endpoint)
	if err != nil {
		return agent.Transport{}, err
	}
	if address != nil {
		return agent.HTTPTransport(endpoint)
	}
	return agent.Transport{Name: "pipe", Connect: connectEmbedded}, nil
}

func connectEmbedded(ctx context.Context, endpoint string) (*objectapi.Client, string, func() error, error) {
	client, closeStorage, err := storage.OpenEmbedded(ctx, endpoint)
	return client, endpoint, closeStorage, err
}
