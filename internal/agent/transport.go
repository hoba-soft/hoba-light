package agent

import (
	"context"
	"errors"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

type storageReader = objectapi.Reader

// Transport is selected by the executable that hosts the agent.
type Transport struct {
	Name    string
	Client  string
	Source  sourceplugin.Connect
	Connect func(ctx context.Context, endpoint string) (client *objectapi.Client, localRoot string, close func() error, err error)
}

// HTTPTransport selects the network client for an HTTP(S) storage endpoint.
func HTTPTransport(endpoint string) (Transport, error) {
	address, err := objectapi.StorageURL(endpoint)
	if err != nil {
		return Transport{}, err
	}
	if address == nil {
		return Transport{}, errors.New("hobalight-agent requires an HTTP(S) storage URL; use hobalight for local storage")
	}
	return Transport{Name: "http", Connect: connectHTTP}, nil
}

func connectHTTP(ctx context.Context, endpoint string) (*objectapi.Client, string, func() error, error) {
	client, err := objectapi.New(endpoint)
	if err != nil {
		return nil, "", nil, err
	}
	client.Context = ctx
	return client, "", func() error { client.HTTP.CloseIdleConnections(); return nil }, nil
}
