package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	hashpkg "hash"
	"io"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/model"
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
func (s *Agent) openChunk(ctx context.Context, chunk model.Chunk) (io.ReadCloser, error) {
	z, err := s.openArchive(chunk.Blob)
	if err != nil {
		return nil, err
	}
	if len(z.File) != 1 {
		z.Close()
		return nil, errors.New("blob must contain exactly one file")
	}
	if z.File[0].UncompressedSize64 != uint64(chunk.Size) {
		z.Close()
		return nil, errors.New("blob size does not match file metadata")
	}
	r, err := z.File[0].Open()
	if err != nil {
		z.Close()
		return nil, err
	}
	return &checkedBlob{ReadCloser: r, archive: z, sum: sha256.New(), expected: chunk.Blob[:64], ctx: ctx}, nil
}

// openContent is the shared content stream for view, diff and restore. Only one
// archive is open at a time, even for files containing millions of chunks.
func (s *Agent) openContent(ctx context.Context, f File) (io.ReadCloser, error) {
	if f.Error != "" {
		return nil, fmt.Errorf("file was not backed up: %s", f.Error)
	}
	if f.Blob == "" && len(f.Chunks) == 0 && f.Size == 0 {
		return io.NopCloser(strings.NewReader("")), nil
	} // Absent side of a diff.
	if err := f.ValidateContent(); err != nil {
		return nil, err
	}
	return &fileContent{agent: s, ctx: ctx, chunks: f.ContentChunks()}, nil
}

type fileContent struct {
	agent     *Agent
	ctx       context.Context
	chunks    []model.Chunk
	current   io.ReadCloser
	remaining int64
	closed    bool
	failure   error
}

func (r *fileContent) Read(p []byte) (int, error) {
	if r.closed {
		return 0, errors.New("file content reader closed")
	}
	if r.failure != nil {
		return 0, r.failure
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if r.current == nil {
			if len(r.chunks) == 0 {
				return 0, io.EOF
			}
			var err error
			r.current, err = r.agent.openChunk(r.ctx, r.chunks[0])
			if err != nil {
				r.failure = err
				return 0, err
			}
			r.remaining = r.chunks[0].Size
			r.chunks = r.chunks[1:]
		}
		n, err := r.current.Read(p)
		r.remaining -= int64(n)
		if r.remaining < 0 {
			err = errors.New("chunk exceeds declared size")
		}
		if err == io.EOF {
			if r.remaining != 0 {
				err = errors.New("chunk size mismatch")
			} else {
				err = nil
			}
			err = errors.Join(err, r.current.Close())
			r.current = nil
			if err != nil {
				r.failure = err
				return n, err
			}
			if n > 0 {
				return n, nil
			}
			continue
		}
		if err != nil {
			r.failure = err
		}
		return n, err
	}
}
func (r *fileContent) Close() error {
	r.closed = true
	if r.current != nil {
		err := r.current.Close()
		r.current = nil
		return err
	}
	return nil
}
