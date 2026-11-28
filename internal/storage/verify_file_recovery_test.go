package storage

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/model"
)

// Natively, filesystem enumeration order is unspecified. Force ordering so
// the stale copy is always evaluated first in the regression.
type orderedRecoveryScan struct {
	storageBackend
	trashErr error
}

func (s orderedRecoveryScan) Scan(namespace string, visit func(fs.DirEntry) error) error {
	if namespace != "trash" {
		return s.storageBackend.Scan(namespace, visit)
	}
	entries, err := storageEntries(s.storageBackend, namespace)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := visit(entry); err != nil {
			if errors.Is(err, errStopStorageScan) {
				return nil
			}
			return err
		}
	}
	return s.trashErr
}

func storeRecoveryFile(t *testing.T, s *Storage, id, suffix string, f File) string {
	t.Helper()
	name := filepath.Join(fixtureRoot(s.backend), "trash", id+"-"+suffix)
	data, err := encode(f)
	must(t, err)
	writeFile(t, name, data)
	return name
}

func storeRecoveryBlob(t *testing.T, s *Storage, contents string, trash bool) string {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	entry, err := z.Create("data")
	must(t, err)
	_, err = io.WriteString(entry, contents)
	must(t, err)
	must(t, z.Close())
	id := hash([]byte(contents)) + "B"
	target := s.object(id)
	if trash {
		target = filepath.Join(fixtureRoot(s.backend), "trash", id+"-test")
	}
	writeFile(t, target, data.Bytes())
	return id
}

func assertActiveFileBytes(t *testing.T, s *Storage, id string, expected []byte) {
	t.Helper()
	got, err := s.backend.Read(objectKey(id))
	must(t, err)
	if !bytes.Equal(got, expected) {
		t.Fatalf("active file changed: got %q; want %q", got, expected)
	}
}

func TestRepairSkipsUnusableTrashFileAndKeepsItsPrerequisitesInTrash(t *testing.T) {
	for _, usable := range []bool{true, false} {
		name := "later usable copy"
		if !usable {
			name = "no usable copy"
		}
		t.Run(name, func(t *testing.T) {
			s, sessionID, fileID, blobID := verifyFixture(t)
			var good File
			must(t, s.read(fileID, 'F', &good))
			assertBefore := []byte("damaged active metadata")
			writeFile(t, s.object(fileID), assertBefore)

			// This candidate has one valid trash chunk but its other chunk
			// cannot be restored. Neither the candidate nor its unique
			// prerequisite should be activated.
			staleBlob := storeRecoveryBlob(t, s, "x", true)
			stale := good
			stale.Blob = ""
			stale.Chunks = []model.Chunk{
				{Blob: staleBlob, Size: 1},
				{Blob: strings.Repeat("f", 64) + "B", Size: good.Size - 1},
			}
			stale.SealChunkManifest()
			storeRecoveryFile(t, s, fileID, "a-stale", stale)
			if usable {
				storeRecoveryFile(t, s, fileID, "z-good", good)
				// An equivalent legacy encoding is not a distinct graph.
				legacy := good
				legacy.Blob, legacy.Chunks, legacy.ChunkManifestSHA256 = blobID, nil, ""
				storeRecoveryFile(t, s, fileID, "z-legacy", legacy)
				must(t, s.trashObject(blobID, "orphan"))
			}
			s.backend = orderedRecoveryScan{storageBackend: s.backend}
			var output strings.Builder
			err := s.verify([]string{"--repair", sessionID}, &output)
			if usable {
				must(t, err)
				blobRepair := strings.Index(output.String(), "Repaired "+blobID)
				fileRepair := strings.Index(output.String(), "Repaired "+fileID)
				if blobRepair < 0 || fileRepair < blobRepair {
					t.Fatalf("metadata must follow its repaired blob: %s", output.String())
				}
				var repaired File
				must(t, s.read(fileID, 'F', &repaired))
				if !repaired.SameContentReferences(good) {
					t.Fatalf("selected the wrong file metadata: %+v", repaired)
				}
			} else {
				if err == nil {
					t.Fatal("unusable file metadata was recovered")
				}
				assertActiveFileBytes(t, s, fileID, assertBefore)
			}
			if _, err := s.backend.Inspect(objectKey(staleBlob)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("rejected candidate's prerequisite was activated: %v", err)
			}
		})
	}
}

func TestRepairRefusesAmbiguousFileGraphs(t *testing.T) {
	s, sessionID, fileID, _ := verifyFixture(t)
	var good File
	must(t, s.read(fileID, 'F', &good))
	other := good
	other.Blob = ""
	other.Chunks = []model.Chunk{{Blob: storeRecoveryBlob(t, s, strings.Repeat("z", int(good.Size)), true), Size: good.Size}}
	other.SealChunkManifest()
	storeRecoveryFile(t, s, fileID, "a-good", good)
	storeRecoveryFile(t, s, fileID, "b-other", other)
	before := []byte("damaged active metadata")
	writeFile(t, s.object(fileID), before)
	var output strings.Builder
	if err := s.verify([]string{"--repair", sessionID}, &output); err == nil || !strings.Contains(output.String(), "different chunk references") {
		t.Fatalf("expected reported ambiguity: %v\n%s", err, output.String())
	}
	assertActiveFileBytes(t, s, fileID, before)
	if _, err := s.backend.Inspect(objectKey(other.Chunks[0].Blob)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ambiguous candidate's prerequisite was activated: %v", err)
	}
}

func TestRepairKeepsDecodableActiveFileWithUnavailableBlob(t *testing.T) {
	s, sessionID, fileID, blobID := verifyFixture(t)
	original, err := s.backend.Read(objectKey(fileID))
	must(t, err)
	var other File
	must(t, s.read(fileID, 'F', &other))
	other.Blob = ""
	other.Chunks = []model.Chunk{{Blob: storeRecoveryBlob(t, s, strings.Repeat("z", int(other.Size)), false), Size: other.Size}}
	other.SealChunkManifest()
	storeRecoveryFile(t, s, fileID, "alternative", other)
	must(t, os.Remove(s.object(blobID)))
	if err := s.verify([]string{"--repair", sessionID}, io.Discard); err == nil {
		t.Fatal("missing active content was hidden by replacing valid metadata")
	}
	assertActiveFileBytes(t, s, fileID, original)
}

func TestRepairRefusesFileAfterPartialTrashEnumeration(t *testing.T) {
	s, sessionID, fileID, _ := verifyFixture(t)
	var good File
	must(t, s.read(fileID, 'F', &good))
	storeRecoveryFile(t, s, fileID, "good", good)
	before := []byte("damaged active metadata")
	writeFile(t, s.object(fileID), before)
	s.backend = orderedRecoveryScan{storageBackend: s.backend, trashErr: errors.New("injected incomplete enumeration")}

	var output strings.Builder
	if err := s.verify([]string{"--repair", sessionID}, &output); err == nil ||
		!strings.Contains(output.String(), "injected incomplete enumeration") {
		t.Fatalf("partial file candidate scan should fail closed: %v\n%s", err, output.String())
	}
	assertActiveFileBytes(t, s, fileID, before)
}

func TestRepairRevalidatesSelectedFileGraphBeforeActivation(t *testing.T) {
	s, sessionID, fileID, _ := verifyFixture(t)
	var good File
	must(t, s.read(fileID, 'F', &good))
	storeRecoveryFile(t, s, fileID, "good", good)
	before := []byte("damaged active metadata")
	writeFile(t, s.object(fileID), before)
	v := newVerifier(s, io.Discard)
	if err := v.run([]string{sessionID}); err == nil {
		t.Fatal("repair planning missed the damaged metadata")
	}
	candidate, ok := v.recovery[fileID]
	if !ok {
		t.Fatal("eligible file candidate was missed")
	}

	replacement := good
	replacement.Blob = ""
	replacement.Chunks = []model.Chunk{{Blob: storeRecoveryBlob(t, s, strings.Repeat("z", int(good.Size)), false), Size: good.Size}}
	replacement.SealChunkManifest()
	storeRecoveryFile(t, s, fileID, "good", replacement)
	if err := s.repairObject(fileID, candidate); err == nil || !strings.Contains(err.Error(), "changed after planning") {
		t.Fatalf("planned file graph was replaced with another valid graph: %v", err)
	}
	assertActiveFileBytes(t, s, fileID, before)
}

type unreadableRecoveryFile struct {
	storageBackend
	key string
}

func (s unreadableRecoveryFile) Read(key string) ([]byte, error) {
	if key == s.key {
		return nil, fs.ErrPermission
	}
	return s.storageBackend.Read(key)
}

func TestRepairLeavesUnreadableActiveFileUntouched(t *testing.T) {
	s, sessionID, fileID, _ := verifyFixture(t)
	original, err := s.backend.Read(objectKey(fileID))
	must(t, err)
	var good File
	must(t, s.read(fileID, 'F', &good))
	storeRecoveryFile(t, s, fileID, "good", good)
	backend := s.backend
	s.backend = unreadableRecoveryFile{storageBackend: backend, key: objectKey(fileID)}
	var output strings.Builder
	if err := s.verify([]string{"--repair", sessionID}, &output); err == nil ||
		strings.Contains(output.String(), "Recoverable "+fileID) {
		t.Fatalf("unreadable active metadata should not be scheduled for repair: %v\n%s", err, output.String())
	}
	s.backend = backend
	assertActiveFileBytes(t, s, fileID, original)
}
