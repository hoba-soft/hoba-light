package agent

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func loadConfig(name string) (Config, error) { return config.Load(name) }
func loadConfigAt(name, binaryDirectory string) (Config, error) {
	return config.LoadAt(name, binaryDirectory)
}
func defaultConfigPath(binaryDirectory string) (string, error) {
	return config.DefaultPath(binaryDirectory)
}

func openConfiguredAgent(ctx context.Context, c Config, transport Transport) (*Agent, func() error, error) {
	ring, err := c.EncryptionRing()
	if err != nil {
		return nil, nil, err
	}
	rules, err := compileExcludes(c.Exclude)
	if err != nil {
		return nil, nil, err
	}
	client, localRoot, closeClient, err := transport.Connect(ctx, c.Endpoint())
	if err != nil {
		return nil, nil, err
	}
	s := New(client, localRoot, transport.Source)
	s.clientName = transport.Client
	s.crypto = ring
	s.cacheDir = cacheDirectory(c.Path)
	s.logRoot = filepath.Join(filepath.Dir(c.Path), "logs")
	s.excludes = rules
	s.workers = c.Workers
	s.chunking = c.Chunking
	var index *sql.DB
	s.index = sync.OnceValues(func() (*sql.DB, error) {
		db, err := s.connectIndex()
		index = db
		return db, err
	})
	return s, func() error {
		s.flushFiles()
		if index != nil {
			_ = index.Close()
		}
		return closeClient()
	}, nil
}
