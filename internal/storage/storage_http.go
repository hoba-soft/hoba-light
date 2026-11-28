package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

// repositoryAPI is storage's opaque data plane. It does not decode objects.
type repositoryAPI struct {
	gate    sync.RWMutex
	paused  bool
	release func()
	store   *Storage
	mu      sync.Mutex
}

func (r *repositoryAPI) BeginRequest() (func(), error) {
	r.gate.RLock()
	r.mu.Lock()
	if r.paused {
		r.mu.Unlock()
		r.gate.RUnlock()
		return nil, errors.New("storage maintenance active")
	}
	if r.release == nil {
		release, err := r.store.backend.BeginWrite("http service")
		if err != nil {
			r.mu.Unlock()
			r.gate.RUnlock()
			return nil, err
		}
		r.release = release
	}
	r.mu.Unlock()
	return r.gate.RUnlock, nil
}
func (r *repositoryAPI) Create(id string, body io.Reader) error {
	return r.store.backend.Create(objectKey(id), body)
}
func (r *repositoryAPI) Open(id string) (objectapi.Reader, error) {
	info, err := r.store.backend.Inspect(path.Dir(objectKey(id)))
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("object %s is not a regular file: %w", id, fs.ErrInvalid)
	}
	info, err = r.store.backend.Inspect(objectKey(id))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("object %s is not a regular file: %w", id, fs.ErrInvalid)
	}
	return r.store.backend.Open(objectKey(id))
}
func (r *repositoryAPI) Sessions() ([]string, error) {
	ids := []string{}
	err := r.store.walkObjects(func(id string, err error) error {
		if validObjectID(id) && !validID(id, 'S') {
			return nil
		}
		if err != nil {
			return err
		}
		if validID(id, 'S') {
			ids = append(ids, id)
		}
		return nil
	})
	sort.Strings(ids)
	return ids, err
}

// Keep maintenance excluded between object requests, not merely during each
// upload. The local service lives for one command. Stop/pause it to maintain
// its repository; a remote deployment must likewise stop its writable service.
func (r *repositoryAPI) pause() func() {
	r.gate.Lock()
	r.mu.Lock()
	r.paused = true
	if r.release != nil {
		r.release()
		r.release = nil
	}
	r.mu.Unlock()
	r.gate.Unlock()
	return func() { r.mu.Lock(); r.paused = false; r.mu.Unlock() }
}
func (r *repositoryAPI) close() { r.pause() }

// OpenEmbedded opens local storage for an agent running in the same process.
func OpenEmbedded(ctx context.Context, root string) (*objectapi.Client, func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	store, err := openStore(root)
	if err != nil {
		return nil, nil, err
	}
	repo := &repositoryAPI{store: store}
	client, err := objectapi.New("http://storage.pipe")
	if err != nil {
		return nil, nil, err
	}
	wire, stop := objectapi.LocalHTTP(repo)
	client.Context, client.HTTP = ctx, wire
	closeStorage := sync.OnceFunc(func() {
		stop()
		repo.close()
	})
	if _, err := client.Sessions(); err != nil {
		closeStorage()
		return nil, nil, err
	}
	return client, func() error { closeStorage(); return nil }, nil
}
