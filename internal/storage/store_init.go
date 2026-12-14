package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/atomicfile"
	"gopkg.in/yaml.v3"
)

const storeInitStage = ".hobalight-init"
const pendingMarker = "marker-pending"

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
	data, err := encode(marker)
	if err != nil {
		return err
	}
	return publishStoreFile(root, filepath.Join(root, storeInitStage, pendingMarker), data, nil)
}

func checkStoreInitializationContents(root string, pending bool) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	others := entries[:0]
	for _, entry := range entries {
		if pending && (entry.Name() == legacyStoreMarker || entry.Name() == "objects") {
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
	if len(others) == 0 || len(others) == 1 && others[0].Name() == storeMarker && others[0].Type().IsRegular() {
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

// Add the format once, retaining the user's original comments and settings.
func publishStoreFormat(root string) error {
	name := filepath.Join(root, storeMarker)
	old, err := readPublishedFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(old, &doc); err != nil {
		return err
	}
	field := fmt.Sprintf("store_format: %d\n", storeFormat)
	data := []byte(field)
	if len(old) > 0 {
		data = append(bytes.Clone(old), []byte("\n"+field)...)
		// A flow mapping or an explicit YAML document end cannot be appended to.
		var check struct {
			Format int `yaml:"store_format"`
		}
		if err := yaml.Unmarshal(data, &check); err != nil || check.Format != storeFormat {
			if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
				return fmt.Errorf("invalid configuration in %s", name)
			}
			mapping := doc.Content[0]
			for i := 0; i < len(mapping.Content); i += 2 {
				if mapping.Content[i].Value == "store_format" {
					return fmt.Errorf("store_format already set in %s", name)
				}
			}
			mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "store_format"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(storeFormat)})
			data, err = yaml.Marshal(&doc)
			if err != nil {
				return err
			}
		}
	}
	return publishStoreFile(root, name, data, old)
}

func publishStoreFile(root, name string, data, previous []byte) error {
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
	if previous == nil {
		return retryStoreOperation(func() error { return atomicfile.PublishNew(f.Name(), name) })
	}
	fi, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	current, err := readPublishedFile(name)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, previous) {
		return fmt.Errorf("%s changed during initialization", name)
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
	_ = os.Remove(filepath.Join(root, storeInitStage, pendingMarker))
	_ = os.Remove(filepath.Join(root, storeInitStage))
	return readStore(root)
}

func finishStoreInitialization(root string) error {
	marker, err := os.Lstat(filepath.Join(root, storeInitStage, pendingMarker))
	if errors.Is(err, os.ErrNotExist) {
		marker, err = os.Lstat(filepath.Join(root, legacyStoreMarker))
	}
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
	legacy := filepath.Join(root, legacyStoreMarker)
	if data, err := readPublishedFile(legacy); err == nil {
		// Finish an interrupted initialization started by an older executable.
		return publishStoreFile(root, legacy, []byte(fmt.Sprintf("format: %d\n", storeFormat)), data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return publishStoreFormat(root)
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
