package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyRepairFromTrash(t *testing.T) {
	s, sid, fid, bid := verifyFixture(t)
	var file File
	must(t, s.read(fid, 'F', &file))
	must(t, os.Remove(file.Path))
	must(t, s.trashObject(fid, "orphan"))
	must(t, s.trashObject(bid, "orphan"))
	must(t, os.WriteFile(s.object(bid), []byte("damaged active blob"), 0600))
	var out strings.Builder
	if err := s.verify([]string{sid}, &out); err == nil {
		t.Fatal("dry run hid damage")
	}
	if !strings.Contains(out.String(), "Recoverable: 2 objects") {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(s.object(fid)); !os.IsNotExist(err) {
		t.Fatal("dry run wrote metadata")
	}
	data, err := os.ReadFile(s.object(bid))
	must(t, err)
	if string(data) != "damaged active blob" {
		t.Fatal("dry run changed blob")
	}
	out.Reset()
	must(t, s.verify([]string{"--repair", sid}, &out))
	if !strings.Contains(out.String(), "Repaired "+fid) || !strings.Contains(out.String(), "0 integrity issues") {
		t.Fatal(out.String())
	}
	must(t, s.verify([]string{sid}, io.Discard))
	entries, err := os.ReadDir(filepath.Join(fixtureRoot(s.backend), "trash"))
	must(t, err)
	preserved := false
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".broken") {
			data, e := os.ReadFile(filepath.Join(fixtureRoot(s.backend), "trash", entry.Name()))
			must(t, e)
			preserved = preserved || bytes.Equal(data, []byte("damaged active blob"))
		}
	}
	if !preserved {
		t.Fatal("old bytes not preserved")
	}
}
func TestVerifyNeverRecoversFromOriginalSource(t *testing.T) {
	s, sid, _, bid := verifyFixture(t)
	must(t, os.Remove(s.object(bid)))
	var out strings.Builder
	if err := s.verify([]string{"--repair", sid}, &out); err == nil {
		t.Fatal("missing blob passed")
	}
	if strings.Contains(out.String(), "from original file") {
		t.Fatal("storage inspected source")
	}
	if _, err := os.Stat(s.object(bid)); !os.IsNotExist(err) {
		t.Fatal("source was used for repair")
	}
}
func TestRepairRevalidatesBeforeReplacing(t *testing.T) {
	s, _, fid, bid := verifyFixture(t)
	var f File
	must(t, s.read(fid, 'F', &f))
	before, err := os.ReadFile(s.object(bid))
	must(t, err)
	writeFile(t, filepath.Join(fixtureRoot(s.backend), "trash/corrupt-candidate"), []byte("changed after planning"))
	if err = s.repairObject(bid, recoveryCandidate{source: "trash/corrupt-candidate"}); err == nil {
		t.Fatal("source race accepted")
	}
	after, err := os.ReadFile(s.object(bid))
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("active object changed on failed repair")
	}
}
func TestRepairMissingSessionAndExplicitDeletedSession(t *testing.T) {
	s, sid, _, _ := verifyFixture(t)
	must(t, s.trashObject(sid, "broken"))
	var out strings.Builder
	if err := s.verify([]string{sid}, &out); err == nil {
		t.Fatal("explicit missing root not detected")
	}
	if !strings.Contains(out.String(), "Recoverable "+sid) {
		t.Fatal(out.String())
	}
	must(t, s.verify([]string{"--repair", sid}, io.Discard))
	must(t, s.deleteSession(sid, io.Discard))
	must(t, s.verify([]string{"--repair"}, io.Discard))
	if _, err := os.Stat(s.object(sid)); !os.IsNotExist(err) {
		t.Fatal("deleted root resurrected by whole-store repair")
	}
	if err := s.verify([]string{sid[:8]}, io.Discard); err == nil {
		t.Fatal("dry run repaired deleted root")
	}
	must(t, s.verify([]string{"--repair", sid[:8]}, io.Discard))
	refs, err := s.sessionReferences()
	must(t, err)
	if len(refs) != 1 || refs[0].Session != sid {
		t.Fatal("restored session is not discoverable")
	}
}

func TestVerifyRejectsCorruptRecoveryCopy(t *testing.T) {
	s, sid, fid, bid := verifyFixture(t)
	var f File
	must(t, s.read(fid, 'F', &f))
	must(t, os.Remove(f.Path))
	must(t, s.trashObject(bid, "orphan"))
	entries, err := os.ReadDir(filepath.Join(fixtureRoot(s.backend), "trash"))
	must(t, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), bid) {
			must(t, os.WriteFile(filepath.Join(fixtureRoot(s.backend), "trash", e.Name()), []byte("corrupted candidate"), 0600))
		}
	}
	var out strings.Builder
	if err = s.verify([]string{"--repair", sid}, &out); err == nil {
		t.Fatal("bad trash accepted")
	}
	if !strings.Contains(out.String(), "Recoverable: 0 objects") {
		t.Fatal(out.String())
	}
	if _, err = os.Stat(s.object(bid)); !os.IsNotExist(err) {
		t.Fatal("bad trash published")
	}
}
