package storage

import (
	"archive/zip"
	"context"
	"path"
)

type storageArchive struct {
	*zip.Reader
	source storageReader
}

func (z *storageArchive) Close() error { return z.source.Close() }
func (s *Storage) openArchive(key string) (*storageArchive, error) {
	source, err := s.backend.Open(key)
	if err != nil {
		return nil, err
	}
	source, err = s.crypto.Open(context.Background(), path.Base(key), source)
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(source, source.Size())
	if err != nil {
		source.Close()
		return nil, err
	}
	return &storageArchive{Reader: z, source: source}, nil
}
