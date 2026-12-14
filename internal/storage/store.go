package storage

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Old repositories can still carry a format declaration.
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
	return &Storage{backend: backend}
}

// openStore creates a store in a missing or empty directory, or accepts an
// existing store. A non-empty executable directory also supports portable stores.
func openStore(root string) (*Storage, error) { return openConfiguredStore(root, storeMarker) }
func openConfiguredStore(root, configName string) (*Storage, error) {
	info, err := configuredStoreInfo(root, configName)
	if errors.Is(err, os.ErrNotExist) {
		initErr := initializeStore(root, configName)
		info, err = configuredStoreInfo(root, configName)
		if errors.Is(err, os.ErrNotExist) && initErr != nil {
			return nil, initErr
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

func readStoreInfo(root string) (storeInfo, error) { return configuredStoreInfo(root, storeMarker) }
func configuredStoreInfo(root, configName string) (storeInfo, error) {
	// Read the transient claim first. A concurrent opener may publish the
	// objects directory and remove its claim between these reads.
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
		if old.pending() || old.Format != storeFormat || old.Initializing {
			return old, nil
		}
		if err := checkObjectLayout(root, configName); err != nil {
			return storeInfo{}, fmt.Errorf("storage %s is damaged: %v", root, err)
		}
		return old, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return storeInfo{}, err
	}
	if pendingErr == nil {
		var info storeInfo
		if err := yaml.Unmarshal(pending, &info); err != nil || !info.pending() {
			return storeInfo{}, errors.New("invalid storage initialization claim")
		}
		return info, nil
	}
	if err := checkObjectLayout(root, configName); err != nil {
		return storeInfo{}, err
	}
	return storeInfo{Format: storeFormat}, nil
}

// Validate the bucket layout without reading the full backup on every open.
// Empty stores have no object identities yet, so also check the root contents.
func checkObjectLayout(root, configName string) error {
	dir := filepath.Join(root, "objects")
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("storage %s: objects is not a real directory", root)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// A known file must remain recoverable even when an unrelated bucket
	// is damaged. Leave full inventory validation to verify and gc.
	backend := &filesystemStorage{root: root}
	var problem error
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && (name == ".DS_Store" || strings.HasPrefix(name, ".repair-") || strings.HasPrefix(name, ".reencrypt-")) {
			continue
		}
		if _, err := hex.DecodeString(name); len(name) != 2 || err != nil || !e.IsDir() {
			problem = fmt.Errorf("unexpected object bucket %q in %s", name, dir)
			continue
		}
		found := false
		err := backend.Scan("objects/"+name, func(obj os.DirEntry) error {
			id := obj.Name()
			if obj.Type().IsRegular() && (id == ".DS_Store" || strings.HasPrefix(id, ".hobalight-")) {
				return nil
			}
			if obj.Type().IsRegular() && validObjectID(id) && strings.HasPrefix(id, name) {
				found = true
				return errStopStorageScan
			}
			problem = fmt.Errorf("unexpected object %q in bucket %s", id, name)
			return nil
		})
		if found {
			return nil
		}
		if err != nil {
			problem = err
		}
	}
	if problem != nil {
		return fmt.Errorf("unrecognized storage layout: %v", problem)
	}
	return checkEmptyStoreRoot(root, configName)
}

func checkEmptyStoreRoot(root, configName string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		switch name {
		case "objects", "logs", "sessions", "trash", "broken", ".gc.lock", storeInitStage:
			if e.IsDir() {
				continue
			}
		case storeMarker, legacyStoreMarker, ".DS_Store":
			if e.Type().IsRegular() {
				continue
			}
		default:
			if e.Type().IsRegular() && (strings.HasPrefix(name, ".backup-") || name == configName) {
				continue
			}
			if isExecutableDirectory(root) {
				continue
			}
		}
		return fmt.Errorf("unexpected entry %q in empty storage %s", name, root)
	}
	return nil
}

func readStore(root string) (*Storage, error) { return readConfiguredStore(root, storeMarker) }
func readConfiguredStore(root, configName string) (*Storage, error) {
	info, err := configuredStoreInfo(root, configName)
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
	return storeAt(root), nil
}
