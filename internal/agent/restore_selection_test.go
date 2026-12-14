package agent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreSelectionRejectsWrongFileOrPath(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file.txt"), []byte("selected"))
	id, err := s.backup(source)
	must(t, err)
	_, files, err := s.sessionFiles(id)
	must(t, err)
	other := filepath.Join(root, "other")
	writeFile(t, filepath.Join(other, "file.txt"), []byte("unrelated"))
	otherID, err := s.backup(other)
	must(t, err)
	_, otherFiles, err := s.sessionFiles(otherID)
	must(t, err)
	for _, tc := range []struct{ path, fileID string }{
		{"file.txt", otherFiles[0].id},
		{"wrong.txt", files[0].id},
	} {
		destination := filepath.Join(root, "must-not-be-created")
		if _, err := s.restoreResolvedSelection(id, tc.path, destination, tc.fileID, io.Discard); err == nil {
			t.Fatal("accepted an invalid selection")
		}
		if _, err := os.Stat(destination); !os.IsNotExist(err) {
			t.Fatalf("invalid selection touched destination: %v", err)
		}
	}
}
func TestRestorePreparationReportsCheckedMetadata(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	for i := 0; i < 65; i++ {
		writeFile(t, filepath.Join(source, fmt.Sprintf("%03d.txt", i)), []byte("content"))
	}
	id, err := s.backup(source)
	must(t, err)
	checked := 0
	s.progress = func(p progressUpdate) {
		if p.operation == "Restore" && p.total < 0 {
			if strings.Contains(p.text(), "found") {
				t.Fatal(p.text())
			}
			checked = max(checked, p.done)
		}
	}
	_, err = s.restoreItems(t.Context(), id, "", "")
	must(t, err)
	if checked != 64 {
		t.Fatalf("preparation did not update: %d", checked)
	}
}
