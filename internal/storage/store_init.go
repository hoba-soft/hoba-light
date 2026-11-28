package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/atomicfile"
)

const storeInitStage = ".hobalight-init"

// A durable pending marker records that initialization was authorized before any
// object namespace existed. Any opener may finish it, including after a crash.
func claimStoreInitialization(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	if err := checkStoreInitializationContents(root, false); err != nil {
		return err
	}
	marker := storeInfo{Format: initializingStoreFormat, Initializing: true}
	return publishStoreInfo(root, marker, true)
}

func checkStoreInitializationContents(root string, pending bool) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	others := entries[:0]
	for _, entry := range entries {
		if pending && (entry.Name() == storeMarker || entry.Name() == "objects") {
			continue
		}
		if entry.Name() == storeInitStage {
			if err := checkStoreInitStage(filepath.Join(root, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		others = append(others, entry)
	}
	if len(others) == 0 || len(others) == 1 && others[0].Name() == "hobalight.conf" && others[0].Type().IsRegular() {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	rootInfo, rootErr := os.Stat(root)
	binaryInfo, execErr := os.Stat(filepath.Dir(executable))
	if execErr != nil || rootErr != nil || !os.SameFile(rootInfo, binaryInfo) {
		return fmt.Errorf("storage %s is not empty and is not a hobalight store", root)
	}
	for _, entry := range others {
		switch strings.ToLower(entry.Name()) {
		case "objects", "sessions", "logs", "trash", "broken":
			return fmt.Errorf("cannot initialize storage: %s already exists", filepath.Join(root, entry.Name()))
		}
	}
	return nil
}

func checkStoreInitStage(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("storage initialization staging path %s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "marker-") || !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected entry in storage initialization staging path: %s", filepath.Join(dir, entry.Name()))
		}
	}
	return nil
}

func publishStoreInfo(root string, marker storeInfo, claim bool) error {
	data, err := encode(marker)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, storeInitStage)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkStoreInitStage(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "marker-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	name := filepath.Join(root, storeMarker)
	if claim {
		return retryStoreOperation(func() error { return atomicfile.PublishNew(f.Name(), name) })
	}
	return renameRetry(f.Name(), name)
}

func completeStoreInitialization(root string) (*Storage, error) {
	if err := finishStoreInitialization(root); err != nil {
		// A concurrent opener may already have finished and started using objects/.
		if store, readErr := readStore(root); readErr == nil {
			return store, nil
		}
		return nil, err
	}
	_ = os.Remove(filepath.Join(root, storeInitStage))
	return readStore(root)
}

func finishStoreInitialization(root string) error {
	marker, err := os.Lstat(filepath.Join(root, storeMarker))
	if err != nil {
		return err
	}
	if !marker.Mode().IsRegular() {
		return fmt.Errorf("storage %s: pending initialization marker is not a regular file", root)
	}
	if err := checkStoreInitializationContents(root, true); err != nil {
		return err
	}
	objects := filepath.Join(root, "objects")
	if err := os.Mkdir(objects, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := checkEmptyObjectNamespace(objects); err != nil {
			return err
		}
	}
	info, err := readStoreInfo(root)
	if err != nil {
		return err
	}
	if !info.pending() {
		_, err := readyStore(root, info)
		return err
	}
	return publishStoreInfo(root, storeInfo{Format: storeFormat}, false)
}

func checkEmptyObjectNamespace(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("cannot finish storage initialization: %s is not a directory", dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	entries, err := f.Readdirnames(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("cannot finish storage initialization: %s is not empty", dir)
	}
	return nil
}
