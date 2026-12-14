package storage

import (
	"bytes"

	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func hash(b []byte) string              { return model.Hash(b) }
func encode(v any) ([]byte, error)      { return model.Encode(v) }
func validID(id string, kind byte) bool { return model.ValidID(id, kind) }

// put creates metadata without replacing an existing object. Identical bytes
// are reusable; a conflicting identity requires explicit storage maintenance.
func (s *Storage) put(id string, data []byte) error {
	if err := s.crypto.CheckWrite(); err != nil {
		return err
	}
	key := objectKey(id)
	check := func(old []byte) error {
		plain, err := s.crypto.Decode(id, old)
		if err != nil {
			return err
		}
		if bytes.Equal(plain, data) {
			return nil
		}
		return fmt.Errorf("object %s: content conflict; existing object preserved", id)
	}
	if old, err := s.backend.Read(key); err == nil {
		return check(old)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	encoded, err := s.crypto.Encode(id, data)
	if err != nil {
		return err
	}
	if err = s.backend.Create(key, bytes.NewReader(encoded)); errors.Is(err, fs.ErrExist) {
		old, e := s.backend.Read(key)
		if e != nil {
			return e
		}
		return check(old)
	}
	return err
}

func (s *Storage) resolve(prefix string, kind byte) (string, error) {
	return s.resolveKinds(prefix, string(kind))
}

func (s *Storage) resolveKinds(prefix, kinds string) (string, error) {
	prefix, kinds, err := model.ParseObjectPrefix(prefix, kinds)
	if err != nil {
		return "", err
	}

	found := ""
	err = s.backend.Scan("objects/"+prefix[:2], func(e fs.DirEntry) error {
		n := e.Name()
		if !e.IsDir() && len(n) == 65 && strings.ContainsRune(kinds, rune(n[64])) && validID(n, n[64]) && strings.HasPrefix(n, prefix) {
			if found != "" {
				return errors.New("ambiguous hash: provide more characters")
			}
			found = n
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("object not found")
	}
	if err != nil {
		return "", err
	}

	if found == "" {
		return "", errors.New("object not found")
	}
	return found, nil
}

func (s *Storage) read(id string, kind byte, out any) error {
	if (kind != 'S' && kind != 'F') || !validID(id, kind) {
		return errors.New("invalid object reference")
	}
	b, err := s.backend.Read(objectKey(id))
	if err != nil {
		return err
	}
	b, err = s.crypto.Decode(id, b)
	if err != nil {
		return err
	}
	return decodeObject(id, kind, b, out)
}

func decodeObject(id string, kind byte, b []byte, out any) error {
	return model.DecodeObject(id, kind, b, out)
}
