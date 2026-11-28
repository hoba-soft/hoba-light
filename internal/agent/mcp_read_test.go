package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPReadChecksTheRestOfAPreviewedChunk(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("a good file"))
	session, err := s.backup(source)
	must(t, err)
	_, files, err := s.sessionFiles(session)
	must(t, err)
	file := files[0]
	var damaged bytes.Buffer
	archive := zip.NewWriter(&damaged)
	entry, err := archive.Create("data")
	must(t, err)
	_, err = entry.Write([]byte("a bad  file"))
	must(t, err)
	must(t, archive.Close())
	writeFile(t, s.object(file.metadata.ContentChunks()[0].Blob), damaged.Bytes())

	_, err = readMCPFile(context.Background(), s, mcpReadArgs{FileID: file.id, MaxBytes: 1})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("bounded preview must validate the entire chunk: %v", err)
	}
}

func TestMCPReadByteRanges(t *testing.T) {
	body := []byte{'a', 'b', 'c', 'd', 'e', 0, 255, 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p'}
	s, session, file := backupChunkFixture(t, body)

	ctx := context.Background()
	tail, err := readMCPFile(ctx, s, mcpReadArgs{SessionID: session, Path: "file", Offset: 12})
	must(t, err)
	if tail.Data != "mnop" || tail.Encoding != "utf-8" || tail.Offset != 12 || tail.NextOffset != nil || tail.Truncated {
		t.Fatalf("unexpected tail: %+v", tail)
	}

	// These chunks are outside the range. Removing them proves that preview
	// does not touch either side, even though the read crosses a boundary.
	must(t, os.Remove(s.object(file.Chunks[0].Blob)))
	must(t, os.Remove(s.object(file.Chunks[3].Blob)))
	got, err := readMCPFile(ctx, s, mcpReadArgs{SessionID: session, Path: "file", Offset: 5, MaxBytes: 5})
	must(t, err)
	if got.Offset != 5 || got.NextOffset == nil || *got.NextOffset != 10 || !got.Truncated ||
		got.Encoding != "base64" || got.Data != base64.StdEncoding.EncodeToString(body[5:10]) {
		t.Fatalf("unexpected binary range: %+v", got)
	}

	end, err := readMCPFile(ctx, s, mcpReadArgs{SessionID: session, Path: "file", Offset: int64(len(body))})
	must(t, err)
	if end.Offset != int64(len(body)) || end.Data != "" || end.NextOffset != nil || end.Truncated {
		t.Fatalf("unexpected EOF response: %+v", end)
	}

	for _, offset := range []int64{-1, int64(len(body)) + 1, math.MaxInt64} {
		if _, err := readMCPFile(ctx, s, mcpReadArgs{SessionID: session, Path: "file", Offset: offset}); err == nil || !strings.Contains(err.Error(), "offset") {
			t.Fatalf("expected an offset error for %d, got %v", offset, err)
		}
	}
}

func TestMCPReadChecksSkippedPrefixOfSelectedChunk(t *testing.T) {
	s, session, file := backupChunkFixture(t, []byte("abcdXbcd"))
	// The last three bytes in the two chunks are equal. Reading just one of
	// those bytes must still detect the corruption in the skipped prefix.
	writeFile(t, s.object(file.Chunks[0].Blob), readFile(t, s.object(file.Chunks[1].Blob)))
	_, err := readMCPFile(context.Background(), s, mcpReadArgs{SessionID: session, Path: "file", Offset: 1, MaxBytes: 1})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("preview skipped checksum verification: %v", err)
	}
}
