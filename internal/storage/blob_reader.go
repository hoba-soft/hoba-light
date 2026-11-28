package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	hashpkg "hash"
	"io"
)

type checkedBlob struct {
	io.ReadCloser
	archive  *storageArchive
	sum      hashpkg.Hash
	expected string
	ctx      context.Context
}

func (b *checkedBlob) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	b.sum.Write(p[:n])
	if err == io.EOF && hex.EncodeToString(b.sum.Sum(nil)) != b.expected {
		err = errors.New("blob checksum mismatch")
	}
	return n, err
}
func (b *checkedBlob) Close() error { return errors.Join(b.ReadCloser.Close(), b.archive.Close()) }

// openBlob verifies one opaque blob independently of file metadata.
func (s *Storage) openBlob(ctx context.Context, id string) (io.ReadCloser, error) {
	if !validID(id, 'B') {
		return nil, errors.New("invalid blob reference")
	}
	z, err := s.openArchive(objectKey(id))
	if err != nil {
		return nil, err
	}
	if len(z.File) != 1 {
		z.Close()
		return nil, errors.New("blob must contain exactly one file")
	}
	r, err := z.File[0].Open()
	if err != nil {
		z.Close()
		return nil, err
	}
	return &checkedBlob{ReadCloser: r, archive: z, sum: sha256.New(), expected: id[:64], ctx: ctx}, nil
}
