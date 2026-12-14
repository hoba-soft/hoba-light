package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"gopkg.in/yaml.v3"
)

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func encode(v any) ([]byte, error) { return yaml.Marshal(v) }

// put creates metadata without replacing an existing object. Identical bytes
// are reusable; a conflicting identity requires explicit storage maintenance.
func (s *Agent) put(id string, data []byte) error { return s.putAgent(id, data) }

func (s *Agent) resolve(prefix string, kind byte) (string, error) {
	return s.resolveKinds(prefix, string(kind))
}

func (s *Agent) resolveKinds(prefix, kinds string) (string, error) {
	if len(prefix) > 0 && strings.ContainsRune(kinds, rune(prefix[len(prefix)-1])) && (len(prefix) == 65 || prefix[len(prefix)-1] == 'S') {
		kinds = prefix[len(prefix)-1:]
		prefix = prefix[:len(prefix)-1]
	}
	if len(prefix) < 8 || len(prefix) > 64 {
		return "", errors.New("object hash must contain 8 to 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(prefix + strings.Repeat("0", len(prefix)%2)); err != nil {
		return "", errors.New("invalid hexadecimal hash")
	}
	prefix = strings.ToLower(prefix)
	return s.resolveAgent(prefix, kinds)
}

func validID(id string, kind byte) bool {
	if len(id) != 65 || id[64] != kind {
		return false
	}
	_, err := hex.DecodeString(id[:64])
	return err == nil
}

// Sessions hash their exact YAML bytes. Companions hash Identity (including any error);
// legacy companions whose IDs hash the full YAML remain readable.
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
	if !validID(id, kind) {
		return errors.New("invalid object reference")
	}
	if kind == 'S' {
		if hash(b) != id[:64] {
			return errors.New("session checksum mismatch")
		}
		return yaml.Unmarshal(b, out)
	}
	var f File
	if err := yaml.Unmarshal(b, &f); err != nil {
		return err
	}
	identityBytes, err := encode(f.Identity)
	if err != nil {
		return err
	}
	if hash(identityBytes) != id[:64] && hash(b) != id[:64] {
		return errors.New("file metadata checksum mismatch")
	}
	if err := f.ValidateContent(); err != nil {
		return err
	}
	destination, ok := out.(*File)
	if !ok {
		return errors.New("file metadata destination must be *File")
	}
	*destination = f
	return nil
}
