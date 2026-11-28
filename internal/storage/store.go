package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// storeMarker identifies an initialized store. Commands refuse to run without
// it, so an unmounted drive or a mistyped path is never treated as a new store.
const (
	storeMarker = "store.yaml"
	storeFormat = 1
	// A pending marker must also be rejected by readers that predate initialization recovery.
	initializingStoreFormat = -1
)

type storeInfo struct {
	Format       int  `yaml:"format"`
	Initializing bool `yaml:"initializing,omitempty"`
}

func (i storeInfo) pending() bool { return i.Format == initializingStoreFormat && i.Initializing }

func storeAt(root string) *Storage {
	return storeWithBackend(&filesystemStorage{root: root})
}

func storeWithBackend(backend storageBackend) *Storage {
	return &Storage{trashRetentionDays: defaultTrashRetentionDays, backend: backend}
}

// openStore creates a store in a missing or empty directory, or accepts an
// existing store. A non-empty executable directory also supports portable stores.
func openStore(root string) (*Storage, error) {
	info, err := readStoreInfo(root)
	if errors.Is(err, os.ErrNotExist) {
		claimErr := claimStoreInitialization(root)
		info, err = readStoreInfo(root)
		if errors.Is(err, os.ErrNotExist) && claimErr != nil {
			return nil, claimErr
		}
	}
	if err != nil {
		return nil, err
	}
	if info.pending() {
		return completeStoreInitialization(root)
	}
	return readyStore(root, info)
}

func readStoreInfo(root string) (storeInfo, error) {
	var info storeInfo
	b, err := readPublishedFile(filepath.Join(root, storeMarker))
	if errors.Is(err, os.ErrNotExist) {
		return info, err
	}
	if err != nil {
		return info, fmt.Errorf("storage %s is not available: %w", root, err)
	}
	if err = yaml.Unmarshal(b, &info); err != nil {
		return info, fmt.Errorf("storage %s: %s: %w", root, storeMarker, err)
	}
	return info, nil
}

func readStore(root string) (*Storage, error) {
	info, err := readStoreInfo(root)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(root); errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("storage %s is not available: check the storage path", root)
		}
		return nil, fmt.Errorf("storage %s is not an initialized hobalight store: check the storage path", root)
	}
	if err != nil {
		return nil, err
	}
	if info.pending() {
		return nil, fmt.Errorf("storage %s initialization is incomplete: open it with the agent to resume", root)
	}
	return readyStore(root, info)
}

func readyStore(root string, info storeInfo) (*Storage, error) {
	if info.Format != storeFormat || info.Initializing {
		return nil, fmt.Errorf("storage %s uses unsupported format %d", root, info.Format)
	}
	for _, d := range []string{"objects"} {
		if info, err := os.Stat(filepath.Join(root, d)); err != nil {
			return nil, fmt.Errorf("storage %s is damaged: %w", root, err)
		} else if !info.IsDir() {
			return nil, fmt.Errorf("storage %s is damaged: %s is not a directory", root, d)
		}
	}
	return storeAt(root), nil
}
