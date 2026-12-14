package agent

import (
	"errors"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func hash(b []byte) string              { return model.Hash(b) }
func encode(v any) ([]byte, error)      { return model.Encode(v) }
func validID(id string, kind byte) bool { return model.ValidID(id, kind) }

// put creates metadata without replacing an existing object. Identical bytes
// are reusable; a conflicting identity requires explicit storage maintenance.
func (s *Agent) put(id string, data []byte) error { return s.putAgent(id, data) }

func (s *Agent) resolve(prefix string, kind byte) (string, error) {
	return s.resolveKinds(prefix, string(kind))
}

func (s *Agent) resolveKinds(prefix, kinds string) (string, error) {
	prefix, kinds, err := model.ParseObjectPrefix(prefix, kinds)
	if err != nil {
		return "", err
	}

	return s.resolveAgent(prefix, kinds)
}

func (s *Agent) read(id string, kind byte, out any) error {
	if (kind != 'S' && kind != 'F') || !validID(id, kind) {
		return errors.New("invalid object reference")
	}
	b, err := s.readObject(id)
	if err != nil {
		return err
	}
	if err := decodeObject(id, kind, b, out); err != nil {
		return err
	}
	if f, ok := out.(*File); ok && kind == 'F' {
		s.rememberFile(id, f.Identity)
	} else if session, ok := out.(*Session); ok && kind == 'S' && s.cacheDir != "" {
		s.saveBrowseHeader(cacheHeader(id, *session), *session)
	}
	return nil
}

func decodeObject(id string, kind byte, b []byte, out any) error {
	return model.DecodeObject(id, kind, b, out)
}
