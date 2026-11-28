package agent

import (
	"context"
	"io"
	"path/filepath"
	"testing"
)

func TestFileAndDirectoryBackupsReuseFileObjects(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	file := filepath.Join(source, "one")
	other := filepath.Join(source, "two")
	writeFile(t, file, []byte("one"))
	writeFile(t, other, []byte("two"))
	s := newStore(t, filepath.Join(root, "store"))
	var summary backupSummary
	first, err := s.backupWithSummary(file, &summary)
	must(t, err)
	_, err = s.backupWithSummary(other, &summary)
	must(t, err)
	if summary.newFiles != 1 {
		t.Fatalf("unexpected new files: %+v", summary)
	}
	_, err = s.backupWithSummary(source, &summary)
	must(t, err)
	if summary.newFiles != 0 {
		t.Fatalf("unexpected new files: %+v", summary)
	}
	_, err = s.backupWithSummary(file, &summary)
	must(t, err)
	if summary.newFiles != 0 {
		t.Fatalf("unexpected new files: %+v", summary)
	}
	_, err = s.backupWithSummary(other, &summary)
	must(t, err)
	if summary.newFiles != 0 {
		t.Fatalf("unexpected new files: %+v", summary)
	}
	_, err = s.backupWithSummary(source, &summary)
	must(t, err)
	if summary.newFiles != 0 {
		t.Fatalf("unexpected new files: %+v", summary)
	}
	header, err := s.scanDiffSession(context.Background(), first, func(string) error { return nil })
	must(t, err)
	if header.Source != portable(file) {
		t.Fatal("streamed metadata lost file source")
	}
	must(t, s.verify(nil, io.Discard))
}
