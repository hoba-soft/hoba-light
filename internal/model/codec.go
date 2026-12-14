package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"gopkg.in/yaml.v3"
)

func Hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func Encode(v any) ([]byte, error) { return yaml.Marshal(v) }

// ParseObjectPrefix normalizes the digest and narrows kinds for explicit suffixes.
// An F on a short prefix is a hexadecimal digit. S is always unambiguous.
func ParseObjectPrefix(prefix, kinds string) (string, string, error) {
	if len(prefix) > 0 && strings.ContainsRune(kinds, rune(prefix[len(prefix)-1])) && (len(prefix) == 65 || prefix[len(prefix)-1] == 'S') {
		kinds = prefix[len(prefix)-1:]
		prefix = prefix[:len(prefix)-1]
	}
	if len(prefix) < 8 || len(prefix) > 64 {
		return "", "", errors.New("object hash must contain 8 to 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(prefix + strings.Repeat("0", len(prefix)%2)); err != nil {
		return "", "", errors.New("invalid hexadecimal hash")
	}
	return strings.ToLower(prefix), kinds, nil
}

func ValidID(id string, kind byte) bool {
	if len(id) != 65 || id[64] != kind {
		return false
	}
	_, err := hex.DecodeString(id[:64])
	return err == nil
}

// Sessions hash their exact YAML bytes. Companions hash Identity (including any error);
// legacy companions whose IDs hash the full YAML remain readable.
func DecodeObject(id string, kind byte, b []byte, out any) error {
	if !ValidID(id, kind) {
		return errors.New("invalid object reference")
	}
	if kind == 'S' {
		if Hash(b) != id[:64] {
			return errors.New("session checksum mismatch")
		}
		return yaml.Unmarshal(b, out)
	}
	var f File
	if err := yaml.Unmarshal(b, &f); err != nil {
		return err
	}
	identityBytes, err := Encode(f.Identity)
	if err != nil {
		return err
	}
	if Hash(identityBytes) != id[:64] && Hash(b) != id[:64] {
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
