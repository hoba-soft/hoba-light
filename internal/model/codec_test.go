package model

import (
	"strings"
	"testing"
)

func TestParseObjectPrefix(t *testing.T) {
	full := strings.Repeat("A", 64)
	for _, tc := range []struct{ input, kinds, prefix, selected, message string }{
		{"ABCDEF12S", "SF", "abcdef12", "S", ""},
		{"ABCDEF12F", "SF", "abcdef12f", "SF", ""},
		{full + "F", "SF", strings.ToLower(full), "F", ""},
		{"abcdef12s", "SF", "", "", "invalid hexadecimal hash"},
		{"abcdef12S", "F", "", "", "invalid hexadecimal hash"},
		{"abcdef1S", "S", "", "", "object hash must contain 8 to 64 hexadecimal characters"},
		{full + "F", "S", "", "", "object hash must contain 8 to 64 hexadecimal characters"},
	} {
		prefix, kinds, err := ParseObjectPrefix(tc.input, tc.kinds)
		var message string
		if err != nil {
			message = err.Error()
		}
		if message != tc.message || prefix != tc.prefix || kinds != tc.selected {
			t.Errorf("%q (%s) returned %q, %q, %v", tc.input, tc.kinds, prefix, kinds, err)
		}
	}
}

func TestDecodeObjectChecksums(t *testing.T) {
	session := []byte("directory: /tmp\n")
	id := Hash(session) + "S"
	var s Session
	if err := DecodeObject(id, 'S', session, &s); err != nil || s.Directory != "/tmp" {
		t.Fatalf("session: %+v, %v", s, err)
	}
	if err := DecodeObject(id, 'S', append(session, '\n'), &s); err == nil || err.Error() != "session checksum mismatch" {
		t.Fatalf("modified session: %v", err)
	}

	identity := []byte("error: denied\npath: x\nsize: 0\ncreated: null\nmodified: \"\"\n")
	metadata := append([]byte("# comment\n"), identity...)
	for _, id := range []string{Hash(identity) + "F", Hash(metadata) + "F"} {
		var f File
		if err := DecodeObject(id, 'F', metadata, &f); err != nil || f.Error != "denied" {
			t.Fatalf("file: %+v, %v", f, err)
		}
		changed := []byte(strings.Replace(string(metadata), "denied", "missing", 1))
		if err := DecodeObject(id, 'F', changed, &f); err == nil || err.Error() != "file metadata checksum mismatch" {
			t.Fatalf("changed file: %v", err)
		}
	}
}
