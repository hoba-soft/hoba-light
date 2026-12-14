package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/model"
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

type deniedRecoveryOpen struct {
	storageBackend
	key string
}

func (s deniedRecoveryOpen) Open(key string) (storageReader, error) {
	if key == s.key {
		return nil, fs.ErrPermission
	}
	return s.storageBackend.Open(key)
}

func TestRepairNeedsConclusiveFileCandidateChecks(t *testing.T) {
	for _, mode := range []string{"metadata", "trash blob", "active blob", "corrupt metadata", "corrupt blob"} {
		t.Run(mode, func(t *testing.T) {
			s, sid, fid, bid := verifyFixture(t)
			var good File
			must(t, s.read(fid, 'F', &good))
			storeRecoveryFile(t, s, fid, "a-good", good)
			must(t, s.trashObject(bid, "orphan"))
			bad := []byte("damaged active metadata")
			writeFile(t, s.object(fid), bad)
			alternative := good
			otherID := storeRecoveryBlob(t, s, strings.Repeat("x", int(good.Size)), mode != "active blob")
			alternative.Blob = ""
			alternative.Chunks = []model.Chunk{{Blob: otherID, Size: good.Size}}
			alternative.SealChunkManifest()
			name := storeRecoveryFile(t, s, fid, "b-other", alternative)
			key := "trash/" + filepath.Base(name)
			switch mode {
			case "trash blob":
				key = "trash/" + otherID + "-test"
			case "active blob":
				key = objectKey(otherID)
			case "corrupt metadata":
				writeFile(t, name, []byte("broken"))
			case "corrupt blob":
				writeFile(t, filepath.Join(fixtureRoot(s.backend), "trash", otherID+"-test"), []byte("broken"))
			}
			s.backend = orderedRecoveryScan{storageBackend: s.backend}
			if strings.HasPrefix(mode, "corrupt") {
				must(t, s.verify([]string{"--repair", sid}, io.Discard))
				return
			}
			s.backend = deniedRecoveryOpen{storageBackend: s.backend, key: key}
			var out strings.Builder
			if err := s.verify([]string{"--repair", sid}, &out); err == nil || !strings.Contains(out.String(), fs.ErrPermission.Error()) || strings.Contains(out.String(), "Recoverable "+fid) {
				t.Fatalf("inconclusive repair: %v\n%s", err, out.String())
			}
			assertActiveFileBytes(t, s, fid, bad)
			if _, err := s.backend.Inspect(objectKey(bid)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("activated prerequisite: %v", err)
			}
		})
	}
}

type faultyRecoveryBackend struct {
	storageBackend
	key, fault string
}

func (b faultyRecoveryBackend) Open(key string) (storageReader, error) {
	r, err := b.storageBackend.Open(key)
	if err != nil || key != b.key {
		return r, err
	}
	return faultyRecoveryReader{storageReader: r, fault: b.fault}, nil
}

type faultyRecoveryReader struct {
	storageReader
	fault string
}

func (r faultyRecoveryReader) ReadAt(p []byte, off int64) (int, error) {
	if r.fault == "decrypt" && off == 0 && len(p) == 2 {
		return copy(p, "HE"), nil
	}
	if r.fault == "early EOF" && len(p) > 2 {
		return 0, io.EOF
	}
	return r.storageReader.ReadAt(p, off)
}

func (r faultyRecoveryReader) Read(p []byte) (int, error) {
	if r.fault == "decrypt" {
		return 0, fmt.Errorf("decrypt: %w", fs.ErrNotExist)
	}
	return r.storageReader.Read(p)
}

func (r faultyRecoveryReader) Close() error {
	err := r.storageReader.Close()
	if r.fault == "close" {
		return errors.Join(err, fmt.Errorf("close: %w", fs.ErrNotExist))
	}
	return err
}

func TestRepairRejectsInconclusiveActiveBlobReads(t *testing.T) {
	for _, fault := range []string{"decrypt", "close", "early EOF"} {
		for _, competing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/competing=%t", fault, competing), func(t *testing.T) {
				s, sid, fid, bid := verifyFixture(t)
				target := bid
				if competing {
					var f File
					must(t, s.read(fid, 'F', &f))
					storeRecoveryFile(t, s, fid, "a-good", f)
					must(t, s.trashObject(bid, "orphan"))
					target = storeRecoveryBlob(t, s, strings.Repeat("x", int(f.Size)), false)
					f.Blob = ""
					f.Chunks = []model.Chunk{{Blob: target, Size: f.Size}}
					f.SealChunkManifest()
					storeRecoveryFile(t, s, fid, "b-other", f)
					writeFile(t, s.object(fid), []byte("broken"))
				} else {
					writeFile(t, filepath.Join(fixtureRoot(s.backend), "trash", bid+"-good"), readFile(t, s.object(bid)))
				}
				before := readFile(t, s.object(fid))
				active := readFile(t, s.object(target))
				s.backend = faultyRecoveryBackend{storageBackend: orderedRecoveryScan{storageBackend: s.backend}, key: objectKey(target), fault: fault}
				for _, args := range [][]string{{sid}, {"--repair", sid}} {
					var out strings.Builder
					want := fault + ": " + fs.ErrNotExist.Error()
					if fault == "early EOF" {
						want = io.ErrUnexpectedEOF.Error()
					}
					if err := s.verify(args, &out); err == nil || !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "Recoverable: 0 objects") || strings.Contains(out.String(), "Repaired ") {
						t.Fatalf("uncertain blob read permitted recovery: %v\n%s", err, out.String())
					}
					assertActiveFileBytes(t, s, fid, before)
					assertActiveFileBytes(t, s, target, active)
					if competing {
						if _, err := s.backend.Inspect(objectKey(bid)); !errors.Is(err, fs.ErrNotExist) {
							t.Fatalf("activated competing prerequisite: %v", err)
						}
					}
				}
			})
		}
	}
}

func TestRepairInflatedZIPUncompressedSize(t *testing.T) {
	s, sid, _, bid := verifyFixture(t)
	good := readFile(t, s.object(bid))
	must(t, s.trashObject(bid, "orphan"))
	damaged := bytes.Clone(good)
	// Alter only the central directory's uncompressed size field. All
	// compressed bytes remain readable through the end of the stream.
	directory := bytes.LastIndex(damaged, []byte("PK\x01\x02"))
	if directory < 0 || directory+28 > len(damaged) {
		t.Fatal("missing ZIP directory")
	}
	size := damaged[directory+24 : directory+28]
	binary.LittleEndian.PutUint32(size, binary.LittleEndian.Uint32(size)+1)
	writeFile(t, s.object(bid), damaged)
	var out strings.Builder
	if err := s.verify([]string{sid}, &out); err == nil || !strings.Contains(out.String(), io.ErrUnexpectedEOF.Error()) || !strings.Contains(out.String(), "Recoverable "+bid) {
		t.Fatalf("size mismatch was not recoverable: %v\n%s", err, out.String())
	}
	assertActiveFileBytes(t, s, bid, damaged)
	out.Reset()
	must(t, s.verify([]string{"--repair", sid}, &out))
	if !strings.Contains(out.String(), "Repaired "+bid) {
		t.Fatal(out.String())
	}
	assertActiveFileBytes(t, s, bid, good)
	must(t, s.verify([]string{sid}, io.Discard))
}
