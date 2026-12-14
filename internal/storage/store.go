package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Repository identity stays with the objects, even when a client uses a remote config.
const (
	storeMarker       = "hobalight.conf"
	legacyStoreMarker = "store.yaml"
	storeFormat       = 1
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
	// Read the transient claim first. A concurrent opener may publish the
	// final config and remove its claim between these reads.
	pending, pendingErr := readPublishedFile(filepath.Join(root, storeInitStage, pendingMarker))
	if pendingErr != nil && !errors.Is(pendingErr, os.ErrNotExist) {
		return storeInfo{}, pendingErr
	}
	legacy, err := readPublishedFile(filepath.Join(root, legacyStoreMarker))
	if err == nil {
		var old storeInfo
		if err := yaml.Unmarshal(legacy, &old); err != nil {
			return storeInfo{}, fmt.Errorf("read legacy store marker: %w", err)
		}
		return old, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return storeInfo{}, err
	}
	data, err := readPublishedFile(filepath.Join(root, storeMarker))
	if err == nil {
		var header struct {
			Format *int `yaml:"store_format"`
		}
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		if err := decoder.Decode(&header); err != nil && !errors.Is(err, io.EOF) {
			return storeInfo{}, fmt.Errorf("storage %s: %s: %w", root, storeMarker, err)
		}
		var extra yaml.Node
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			return storeInfo{}, fmt.Errorf("storage %s: expected a single YAML document", root)
		}
		if header.Format != nil {
			return storeInfo{Format: *header.Format}, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return storeInfo{}, err
	}
	if pendingErr == nil {
		var info storeInfo
		if err := yaml.Unmarshal(pending, &info); err != nil || !info.pending() {
			return storeInfo{}, errors.New("invalid storage initialization claim")
		}
		return info, nil
	}
	return storeInfo{}, os.ErrNotExist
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
