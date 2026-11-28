package sourceplugin

import (
	"errors"
	"fmt"
	"os"
)

func storageExclusion(root, source string) (func(string, os.DirEntry) bool, error) {
	if root == "" {
		return func(string, os.DirEntry) bool { return false }, nil
	}
	storageCanonical := canonical(root)
	if within(storageCanonical, canonical(source)) {
		return nil, errors.New("backup source must be outside storage")
	}
	storageInfo, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	return func(name string, d os.DirEntry) bool {
		if d.Type()&os.ModeSymlink != 0 {
			return within(storageCanonical, canonical(name))
		}
		if d.IsDir() {
			info, err := d.Info()
			return err == nil && os.SameFile(info, storageInfo)
		}
		return false
	}, nil
}

func sourceExclusion(request ScanRequest) (func(string, os.DirEntry) bool, error) {
	source := request.Source
	storage, err := storageExclusion(request.Storage, source)
	if err != nil {
		return nil, err
	}
	checks := []func(string, os.DirEntry) bool{storage}
	for _, root := range request.State {
		if root == "" {
			continue
		}
		if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		check, err := storageExclusion(root, source)
		if err != nil {
			return nil, fmt.Errorf("agent state: %w", err)
		}
		checks = append(checks, check)
	}
	return func(name string, entry os.DirEntry) bool {
		for _, check := range checks {
			if check(name, entry) {
				return true
			}
		}
		return false
	}, nil
}
