package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupSummaryChangesAndWrites(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	s := newStore(t, filepath.Join(root, "store"))
	s.workers = 1
	writeFile(t, filepath.Join(source, "a"), []byte("one"))
	writeFile(t, filepath.Join(source, "b"), []byte("two"))
	var first, second, third, repeated backupSummary
	id, err := s.backupWithSummary(source, &first)
	must(t, err)
	if first.newFiles != 2 || first.writes != 2 || first.reused != 0 || first.logicalBytes != 6 || first.writtenBytes == 0 {
		t.Fatalf("%+v", first)
	}
	_, files, err := s.sessionFiles(id)
	must(t, err)
	var total int64
	for _, f := range files {
		info, e := os.Stat(s.object(f.metadata.ContentChunks()[0].Blob))
		must(t, e)
		total += info.Size()
	}
	if first.addedBytes != total {
		t.Fatalf("added %d, actual %d", first.addedBytes, total)
	}
	if first.writtenBytes != total {
		t.Fatalf("written %d, actual %d", first.writtenBytes, total)
	}
	_, err = s.backupWithSummary(source, &second)
	must(t, err)
	if second.newFiles != 0 || second.reused != 2 || second.writes != 0 || second.writtenBytes != 0 || second.addedBytes != 0 {
		t.Fatalf("%+v", second)
	}
	writeFile(t, filepath.Join(source, "a"), []byte("changed"))
	writeFile(t, filepath.Join(source, "c"), []byte("two"))
	_, err = s.backupWithSummary(source, &third)
	must(t, err)
	if third.newFiles != 2 || third.reused != 2 || third.writes != 1 || third.logicalBytes != 13 {
		t.Fatalf("%+v", third)
	}
	_, err = s.backupWithSummary(source, &repeated)
	must(t, err)
	if repeated.newFiles != 0 || repeated.writes != 0 || repeated.reused != 3 || repeated.addedBytes != 0 {
		t.Fatalf("%+v", repeated)
	}
}
func TestBackupSummaryMetadataChangeAndMissingReferences(t *testing.T) {
	s, _, fid, _ := verifyFixture(t)
	var f File
	must(t, s.read(fid, 'F', &f))
	source := filepath.Dir(f.Path)
	must(t, os.RemoveAll(filepath.Join(s.localRoot, "sessions")))
	must(t, os.MkdirAll(filepath.Join(s.localRoot, "sessions"), 0700))
	date := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	must(t, os.Chtimes(f.Path, date, date))
	var summary backupSummary
	_, err := s.backupWithSummary(source, &summary)
	must(t, err)
	if summary.newFiles != 1 || summary.reused != 1 || summary.writes != 0 {
		t.Fatalf("%+v", summary)
	}
}
func TestBackupSummaryFailureAndUnavailableBaseline(t *testing.T) {
	s, sid, fid, bid := verifyFixture(t)
	var f File
	must(t, s.read(fid, 'F', &f))
	source := filepath.Dir(f.Path)
	must(t, os.Remove(s.object(bid)))
	must(t, os.Mkdir(s.object(bid), 0700))
	must(t, os.WriteFile(filepath.Join(s.object(bid), "blocked"), []byte("x"), 0600))
	var summary backupSummary
	id, err := s.backupWithSummary(source, &summary)
	if err == nil || id == "" || summary.failed != 1 || summary.writes != 0 || summary.reused != 0 {
		t.Fatalf("%+v %v", summary, err)
	}
	must(t, os.RemoveAll(s.object(bid)))
	must(t, os.WriteFile(s.object(sid), []byte("broken"), 0600))
	_, err = s.backupWithSummary(source, &summary)
	must(t, err)
	if summary.processed != 1 || summary.failed != 0 {
		t.Fatalf("%+v", summary)
	}
	var text strings.Builder
	must(t, summary.print(&text))
	if !strings.Contains(text.String(), "Files: 1 processed") {
		t.Fatal(text.String())
	}
}
