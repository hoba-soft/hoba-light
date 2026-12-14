package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreTimeDescriptorNanoseconds(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "reserved")
	f, err := os.Create(name)
	must(t, err)
	defer f.Close()
	must(t, os.Rename(name, name+".moved"))
	writeFile(t, name, []byte("replacement"))
	before, err := os.Stat(name)
	must(t, err)
	want := time.Unix(1700000000, 123456789)
	must(t, setRestoreTime(f, want))
	got, err := f.Stat()
	must(t, err)
	replacement, err := os.Stat(name)
	must(t, err)
	if !got.ModTime().Equal(want) || !replacement.ModTime().Equal(before.ModTime()) {
		t.Fatalf("descriptor mtime %v, replacement %v (was %v)", got.ModTime(), replacement.ModTime(), before.ModTime())
	}
}
