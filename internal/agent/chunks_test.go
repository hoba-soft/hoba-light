package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
)

func backupChunkFixture(t *testing.T, data []byte) (*Agent, string, File) {
	t.Helper()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	s.chunking = config.Chunking{Mode: "fixed", Size: 4}
	source := filepath.Join(root, "source", "file")
	writeFile(t, source, data)
	sid, err := s.backup(filepath.Dir(source))
	must(t, err)
	_, files, err := s.sessionFiles(sid)
	must(t, err)
	return s, sid, files[0].metadata
}
func TestChunkStreamAndRestore(t *testing.T) {
	s, sid, f := backupChunkFixture(t, []byte("abcdabcd1234tail!"))
	if f.Blob != "" || len(f.Chunks) != 5 || f.Chunks[0].Blob != f.Chunks[1].Blob {
		t.Fatal(f)
	}
	r, err := s.openContent(context.Background(), f)
	must(t, err)
	_, err = io.CopyN(io.Discard, r, 3)
	must(t, err)
	b := make([]byte, 8)
	_, err = io.ReadFull(r, b)
	must(t, err)
	if string(b) != "dabcd123" {
		t.Fatalf("across boundaries: %q", b)
	}
	must(t, r.Close())
	if _, err = r.Read(b); err == nil {
		t.Fatal("read after close")
	}
	dest := t.TempDir()
	_, err = s.restoreResolved(sid, "", dest, io.Discard)
	must(t, err)
	_, err = s.restoreResolved(sid, "", dest, io.Discard)
	must(t, err)
	if string(readFile(t, filepath.Join(dest, "file"))) != "abcdabcd1234tail!" {
		t.Fatal("restore bytes")
	}
	writeFile(t, filepath.Join(dest, "file"), []byte("abcdXXXX1234tail!"))
	if _, err = s.restoreResolved(sid, "", dest, io.Discard); err == nil {
		t.Fatal("overwrote modified content")
	}
	must(t, s.verify(nil, io.Discard))
}
func TestChunkStreamCancellation(t *testing.T) {
	s, _, f := backupChunkFixture(t, []byte("abcd1234"))
	ctx, cancel := context.WithCancel(context.Background())
	r, err := s.openContent(ctx, f)
	must(t, err)
	defer r.Close()
	var b [1]byte
	_, err = r.Read(b[:])
	must(t, err)
	cancel()
	if _, err = r.Read(b[:]); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestChunkCorruptionStopsRestoreAndGC(t *testing.T) {
	for _, kind := range []string{"missing", "zip", "checksum", "size", "reordered"} {
		t.Run(kind, func(t *testing.T) {
			s, sid, f := backupChunkFixture(t, []byte("abcd1234tail"))
			switch kind {
			case "missing":
				must(t, os.Remove(s.object(f.Chunks[1].Blob)))
			case "zip":
				writeFile(t, s.object(f.Chunks[1].Blob), []byte("invalid ZIP"))
			case "checksum":
				writeFile(t, s.object(f.Chunks[1].Blob), readFile(t, s.object(f.Chunks[0].Blob)))
			case "size":
				f.Chunks[0].Size++
				f.Chunks[1].Size--
			case "reordered":
				f.Chunks[0], f.Chunks[1] = f.Chunks[1], f.Chunks[0]
			}
			if kind == "size" || kind == "reordered" {
				var session Session
				must(t, s.read(sid, 'S', &session))
				changed, err := encode(f)
				must(t, err)
				writeFile(t, s.object(session.Files[0]), changed)
			}
			dest := t.TempDir()
			if err := s.restoreFile(f, dest, "file"); err == nil {
				t.Fatal("accepted damaged content")
			}
			if _, err := os.Stat(filepath.Join(dest, "file")); !os.IsNotExist(err) {
				t.Fatal("left partial output")
			}
			if s.verify([]string{sid}, io.Discard) == nil {
				t.Fatal("verify accepted corruption")
			}
			if (kind == "missing" || kind == "size" || kind == "reordered") && s.gc(io.Discard) == nil {
				t.Fatal("GC accepted a damaged object graph")
			}
		})
	}
}
func TestLegacyAndModeChanges(t *testing.T) {
	s, sid, f := backupChunkFixture(t, []byte("abcdabcd"))
	var session Session
	must(t, s.read(sid, 'S', &session))
	fid := session.Files[0]
	original := readFile(t, s.object(fid))
	for _, mode := range []string{"whole", "cdc", "fixed"} {
		s.chunking = config.Chunking{Mode: mode}
		_, err := s.backup(filepath.Dir(filepath.FromSlash(f.Path)))
		must(t, err)
		if !bytes.Equal(original, readFile(t, s.object(fid))) {
			t.Fatal("rewrote unchanged metadata")
		}
	}
	// Exercise an actual legacy companion, including reuse with a new policy.
	chunk, err := (&sourceBlobs{Agent: s}).backupChunk(strings.NewReader("abcdabcd"), &backupFileWrites{})
	must(t, err)
	f.Chunks = nil
	f.Blob = chunk.Blob
	f.ChunkManifestSHA256 = ""
	legacy, err := encode(f)
	must(t, err)
	writeFile(t, s.object(fid), legacy)
	var loaded File
	must(t, s.read(fid, 'F', &loaded))
	must(t, s.restoreFile(loaded, t.TempDir(), "file"))
	must(t, s.verify(nil, io.Discard))
	s.chunking = config.Chunking{Mode: "fixed", Size: 2}
	_, err = s.backup(filepath.Dir(filepath.FromSlash(f.Path)))
	must(t, err)
	if !bytes.Equal(legacy, readFile(t, s.object(fid))) {
		t.Fatal("legacy metadata rewritten")
	}
	// A missing legacy blob is re-uploaded using the original boundaries.
	must(t, os.Remove(s.object(chunk.Blob)))
	_, err = s.backup(filepath.Dir(filepath.FromSlash(f.Path)))
	must(t, err)
	must(t, s.verify(nil, io.Discard))
}
func TestGCSharedChunksAndRepair(t *testing.T) {
	s, first, f := backupChunkFixture(t, []byte("sameold!"))
	source := filepath.FromSlash(f.Path)
	writeFile(t, source, []byte("samenew!"))
	later := time.Now().Add(time.Hour)
	must(t, os.Chtimes(source, later, later))
	second, err := s.backup(filepath.Dir(source))
	must(t, err)
	_, files, err := s.sessionFiles(second)
	must(t, err)
	g := files[0].metadata
	if f.Chunks[0].Blob != g.Chunks[0].Blob {
		t.Fatal("shared chunk not deduplicated")
	}
	must(t, os.Remove(s.object(first)))
	must(t, s.gc(io.Discard))
	if _, err = os.Stat(s.object(f.Chunks[1].Blob)); !os.IsNotExist(err) {
		t.Fatal("orphan chunk retained")
	}
	for _, c := range g.Chunks {
		if _, err = os.Stat(s.object(c.Blob)); err != nil {
			t.Fatal("live shared chunk removed", err)
		}
	}
	// Repair can recover an individual chunk from storage trash.
	id := g.Chunks[1].Blob
	must(t, os.Rename(s.object(id), filepath.Join(s.localRoot, "trash", id+"-copy.broken")))
	must(t, s.verify([]string{"--repair", second}, io.Discard))
	must(t, s.restoreFile(g, t.TempDir(), "file"))
}
func TestNewMetadataUsesChunksAndLegacyFullHash(t *testing.T) {
	s, sid, _ := backupChunkFixture(t, nil)
	var session Session
	must(t, s.read(sid, 'S', &session))
	data := readFile(t, s.object(session.Files[0]))
	if strings.Contains(string(data), "\nblob:") || !strings.Contains(string(data), "chunks:") {
		t.Fatal(string(data))
	}
	legacy := File{Identity: Identity{Path: "/legacy", Size: 0, Modified: timestamp(time.Now())}, Blob: hash(nil) + "B"}
	b, err := encode(legacy)
	must(t, err)
	var got File
	must(t, decodeObject(hash(b)+"F", 'F', b, &got))
	if got.ContentChunks()[0] != (model.Chunk{Blob: hash(nil) + "B"}) {
		t.Fatal(got)
	}
}
