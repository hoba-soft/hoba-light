package storage

import (
	"io"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func Open(root string) (*Storage, error) { return openStore(root) }

// API exposes only the object protocol. The caller stops serving requests before
// closing it, which releases maintenance guards.
func (s *Storage) API() (objectapi.Repository, func() error) {
	repo := &repositoryAPI{store: s}
	return repo, func() error { repo.close(); return nil }
}

func (s *Storage) Verify(args []string, out io.Writer) error { return s.verify(args, out) }
func (s *Storage) GC(out io.Writer) error                    { return s.gcOptions(out, false, false) }

// SetEncryption configures maintenance keys before starting any operations.
// The opaque object API does not use or disclose these keys.
func (s *Storage) SetEncryption(ring *objectcrypto.Ring) { s.crypto = ring }
