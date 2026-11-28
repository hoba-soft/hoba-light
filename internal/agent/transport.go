package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

type storageReader = objectapi.Reader

func connectStorage(ctx context.Context, c Config) (*objectapi.Client, string, func() error, error) {
	if strings.HasPrefix(c.Storage, "http://") || strings.HasPrefix(c.Storage, "https://") {
		client, err := objectapi.New(c.Storage)
		if err != nil {
			return nil, "", nil, err
		}
		client.Context = ctx
		return client, "", func() error { return nil }, nil
	}
	binary := c.StorageBinary
	if binary == "" {
		executable, err := os.Executable()
		if err != nil {
			return nil, "", nil, err
		}
		binary = filepath.Join(filepath.Dir(executable), "hobalight-storage")
		if runtime.GOOS == "windows" {
			binary += ".exe"
		}
	}
	transport := c.Transport
	if transport == "" {
		transport = "pipe"
	}
	client, closeChild, err := objectapi.Child(ctx, binary, []string{"--config", c.Path, "serve", "--parent", "--transport", transport}, transport, os.Stderr)
	if err != nil {
		return nil, "", nil, err
	}
	client.Context = ctx
	if _, err = client.Sessions(); err != nil {
		closeChild()
		return nil, "", nil, err
	}
	return client, c.Storage, closeChild, nil
}
