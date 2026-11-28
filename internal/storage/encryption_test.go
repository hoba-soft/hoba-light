package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestEncryptedMaintenanceRepairAndDelete(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	src := filepath.Join(root, "source")
	writeFile(t, filepath.Join(src, "keep"), []byte("keep"))
	writeFile(t, filepath.Join(src, "remove"), []byte("remove"))
	sid, e := s.backup(src)
	must(t, e)
	profile, e := objectcrypto.NewProfile("maintenance")
	must(t, e)
	s.crypto, e = objectcrypto.New([]string{"maintenance"}, nil, &profile)
	must(t, e)
	var ids []string
	must(t, s.walkObjects(func(id string, e error) error { ids = append(ids, id); return e }))
	for _, id := range ids {
		encoded, e := s.crypto.Encode(id, readFile(t, s.object(id)))
		must(t, e)
		writeFile(t, s.object(id), encoded)
	}
	var session Session
	must(t, s.read(sid, 'S', &session))
	var f File
	must(t, s.read(session.Files[0], 'F', &f))
	bid := f.ContentChunks()[0].Blob
	// Repair a missing encrypted object using a validated encrypted trash copy.
	must(t, s.trashObject(bid, "broken"))
	var report bytes.Buffer
	must(t, s.verify([]string{sid, "--repair"}, &report))
	if string(readFile(t, s.object(bid))[:4]) != "HEB1" {
		t.Fatal("repair changed representation")
	}
	// Missing keys cannot justify replacement, even when valid trash copies exist.
	must(t, s.trashObject(bid, "broken"))
	writeFile(t, s.object(bid), []byte("HEB1invalid"))
	original := readFile(t, s.object(bid))
	ring := s.crypto
	s.crypto = nil
	report.Reset()
	if s.verify([]string{sid, "--repair"}, &report) == nil {
		t.Fatal("unverified maintenance succeeded")
	}
	if !bytes.Equal(original, readFile(t, s.object(bid))) {
		t.Fatal("unverified object replaced")
	}
	s.crypto = ring
	// Restore the good bytes explicitly to exercise encrypted session rewriting.
	must(t, os.Remove(s.object(bid)))
	must(t, s.verify([]string{sid, "--repair"}, io.Discard))
	next, e := s.deletePath(sid, "remove", io.Discard)
	must(t, e)
	if string(readFile(t, s.object(next))[:4]) != "HES1" {
		t.Fatal("delete leaked plaintext session")
	}
	must(t, s.verify([]string{next}, io.Discard))
	must(t, s.gc(io.Discard))
	// Unknown formats fail safely, before GC can remove any objects.
	raw := readFile(t, s.object(next))
	raw[3] = '9'
	writeFile(t, s.object(next), raw)
	if e = s.gc(io.Discard); e == nil || !strings.Contains(e.Error(), "aborted before moving") {
		t.Fatal(e)
	}
}
