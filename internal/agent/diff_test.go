package agent

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
)

func TestCompareSessionMetadata(t *testing.T) {
	created := "2026-10-25T10:00:00Z"
	sameCreated := created
	changedCreated := "2026-10-25T11:00:00Z"
	before := File{Blob: "content"}
	before.Size = 10
	before.Modified = created
	before.Created = &created
	for _, tc := range []struct {
		name   string
		change func(*File)
		want   bool
	}{
		{"content", func(f *File) { f.Blob = "other" }, true},
		{"size", func(f *File) { f.Size++ }, true},
		{"modified", func(f *File) { f.Modified = changedCreated }, true},
		{"created", func(f *File) { f.Created = &changedCreated }, true},
		{"missing created", func(f *File) { f.Created = nil }, true},
		{"equal created values", func(f *File) { f.Created = &sameCreated }, false},
		{"different source root", func(f *File) { f.Path = "/other/file" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := before
			tc.change(&after)
			changed := !sameFileMetadata(before, after)
			if changed != tc.want {
				t.Fatalf("metadata change: got %v, want %v", changed, tc.want)
			}
		})
	}
}
func TestSessionListNestedAndInvalidPath(t *testing.T) {
	root := t.TempDir()
	source := root + "/source"
	writeFile(t, source+"/nested/file", []byte("data"))
	s := newStore(t, root+"/storage")
	id, err := s.backup(source)
	must(t, err)
	var output strings.Builder
	must(t, s.list([]string{id[:8], "nested"}, &output))
	if !strings.Contains(output.String(), "file  ") || regexp.MustCompile(`[0-9a-f]{8} [FB] `).MatchString(output.String()) {
		t.Fatal(output.String())
	}
	for _, p := range []string{"../escape", "..", "/absolute", "C:/absolute", "missing"} {
		if err = s.list([]string{id[:8], p}, &strings.Builder{}); err == nil {
			t.Fatalf("accepted %s", p)
		}
	}
}

func TestModificationDetails(t *testing.T) {
	created := "2026-10-25T10:00:00Z"
	before := File{Identity: Identity{Size: 1024, Modified: "old"}, Blob: "a"}
	after := File{Identity: Identity{Size: 2048, Created: &created, Modified: "new"}, Blob: "b"}
	details := strings.Join(modificationDetails(before, after), "\n")
	want := "content: changed\nsize: 1.0 KiB (1024 bytes) -> 2.0 KiB (2048 bytes)\ncreated: unavailable -> " + displayTimestamp(created) + "\nmodified: old -> new"
	if details != want {
		t.Fatalf("%s", details)
	}
	if len(modificationDetails(before, before)) != 0 {
		t.Fatal("unchanged metadata has details")
	}
	// Small size changes must stay visible despite human-readable rounding.
	after = before
	after.Size++
	if got := strings.Join(modificationDetails(before, after), "\n"); got != "size: 1.0 KiB (1024 bytes) -> 1.0 KiB (1025 bytes)" {
		t.Fatal(got)
	}
}

func TestDiffSingleSourceAndCombinedSession(t *testing.T) {
	root := t.TempDir()
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	unchanged := filepath.Join(first, "docs", "same.txt")
	modified := filepath.Join(first, "docs", "modified.txt")
	removed := filepath.Join(first, "docs", "removed.txt")
	added := filepath.Join(second, "docs", "same.txt")
	writeFile(t, unchanged, []byte("same"))
	writeFile(t, modified, []byte("old"))
	writeFile(t, removed, []byte("removed"))
	s := newStore(t, filepath.Join(root, "storage"))
	before, err := s.backup(first)
	must(t, err)

	writeFile(t, modified, []byte("new version"))
	must(t, os.Remove(removed))
	writeFile(t, added, []byte("same"))
	_, err = s.runBackup([]config.Source{{Path: first}, {Path: second}}, "", "", io.Discard, io.Discard, nil)
	must(t, err)
	sessions, err := s.client.Sessions()
	must(t, err)
	if len(sessions) != 2 {
		t.Fatalf("expected one single-source and one combined session, got %v", sessions)
	}
	after := sessions[0]
	if after == before {
		after = sessions[1]
	}

	diff := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		must(t, s.diffCommand(args, &out))
		return out.String()
	}
	for _, tc := range []struct {
		old, new    string
		add, remove string
	}{
		{before, after, added, removed},
		{after, before, removed, added},
	} {
		out := diff(tc.old, tc.new)
		for _, want := range []string{"\n+ " + portable(tc.add) + "  ", "\n- " + portable(tc.remove) + "  ", "\n~ " + portable(modified) + "  "} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, portable(unchanged)) {
			t.Fatalf("unchanged file was reported:\n%s", out)
		}
	}

	combinedDir, err := model.TreePath(portable(filepath.Join(first, "docs")))
	must(t, err)
	out := diff(before, "docs", after, combinedDir)
	if !strings.Contains(out, "\n~ modified.txt  ") || !strings.Contains(out, "\n- removed.txt  ") || strings.Contains(out, "\n+ ") {
		t.Fatalf("paired directories lost their relative alignment:\n%s", out)
	}
}

func TestDiffReadsLargeValidChunkMetadata(t *testing.T) {
	s, _, _, blobID := verifyFixture(t)
	const n = 16000
	const chunkSize = int64(len("content"))
	file := File{
		Identity: Identity{
			Path:     portable(filepath.Join(t.TempDir(), "file")),
			Size:     n * chunkSize,
			Modified: "2026-10-25T10:00:00Z",
		},
		Chunks: make([]model.Chunk, n),
	}
	for i := range file.Chunks {
		file.Chunks[i] = model.Chunk{Blob: blobID, Size: chunkSize}
	}
	data, err := encode(file)
	must(t, err)
	if len(data) <= diffMetadataLimit {
		t.Fatalf("fixture metadata is below the old limit: %d bytes", len(data))
	}
	identity, err := encode(file.Identity)
	must(t, err)
	id := hash(identity) + "F"
	must(t, s.put(id, data))

	got, err := s.diffReadFile(id)
	must(t, err)
	if !got.SameContentReferences(file) {
		t.Fatalf("unexpected metadata: %d bytes, %d chunks", got.Size, len(got.Chunks))
	}
}
