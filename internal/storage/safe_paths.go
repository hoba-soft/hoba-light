package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func safeParents(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	current := root
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(current, 0700); err == nil {
				continue
			} else if !errors.Is(err, os.ErrExist) {
				return err
			}
			// Another writer created it. Recheck its type before using it.
			info, err = os.Lstat(current)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("restore parent is not a real directory")
		}
	}
	return nil
}
