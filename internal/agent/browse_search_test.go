package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"github.com/mattn/go-runewidth"
)

func TestBrowseSearchKeepsFirstSessionForEachFileVersion(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	s := newStore(t, filepath.Join(root, "store"))
	firstFile := filepath.Join(source, "docs", "Отчёт.txt")
	writeFile(t, firstFile, []byte("original report\n"))
	writeFile(t, filepath.Join(source, "other", "Отчёт.txt"), []byte("original report\n"))
	writeFile(t, filepath.Join(source, "Отчёт-directory", "unrelated.txt"), []byte("not a name match\n"))
	oldest, err := s.backup(source)
	must(t, err)
	duplicate, err := s.backup(source)
	must(t, err)
	writeFile(t, firstFile, []byte("updated report\n"))
	changed, err := s.backup(source)
	must(t, err)
	// Combined layout preserves file identity, but has different restore paths.
	_, err = s.runBackup([]config.Source{{Path: source}, {Path: firstFile}}, "", "", io.Discard, io.Discard, nil)
	must(t, err)
	refs, err := s.browseReferences(nil)
	must(t, err)
	for i := range refs {
		if refs[i].Session == oldest {
			refs[i].Comment = "initial-token release"
		} else {
			refs[i].Comment = "later release"
		}
	}
	order := slices.Clone(refs)
	ctx := context.Background()
	result, err := s.browseSearch(ctx, refs, "ОТЧЁТ")
	must(t, err)
	if !slices.EqualFunc(refs, order, func(a, b Reference) bool { return a.Session == b.Session }) {
		t.Fatal("search reordered session list")
	}
	if len(result.rows) != 3 {
		t.Fatalf("wanted two paths and one changed version, got %+v", result.rows)
	}
	oldCount := 0
	for _, row := range result.rows {
		v := row.version
		if v.ref.Session == duplicate {
			t.Fatal("retained repeated backup")
		}
		if v.ref.Session == oldest {
			oldCount++
		} else if v.ref.Session != changed {
			t.Fatal("retained combined-layout duplicate")
		}
		if !strings.Contains(row.label, v.ref.Session[:8]+"/"+v.path) || !strings.HasPrefix(row.label, sessionTime(v.ref)) {
			t.Fatal("row lacks first date and restore path")
		}
	}
	if oldCount != 2 || result.rows[0].version.ref.Session != changed {
		t.Fatal("first dates or display ordering wrong")
	}
	result.filter = "docs initial-token"
	result.refresh()
	if len(result.rows) != 1 || result.selectedVersion().ref.Session != oldest {
		t.Fatal("result filter lost earliest session comment")
	}
	v := result.selectedVersion()
	preview, err := s.browsePreview(ctx, v, "text", 8, 80)
	must(t, err)
	if preview.rows[0].label != "original report" {
		t.Fatal("preview uses newer duplicate")
	}
	preview.preview.close()
	restored, err := s.restoreWithContext(ctx, v.ref.Session, v.path, filepath.Join(root, "restore"), v.id, io.Discard)
	must(t, err)
	if string(readFile(t, restored.target)) != "original report\n" {
		t.Fatal("restored wrong version")
	}
	result.filter = ""
	result.refresh()
	if len(result.rows) != 3 {
		t.Fatal("filter discarded search results")
	}
	// A matching directory or session comment is not a filename search match.
	for _, query := range []string{"Отчёт-directory", "release", "does-not-exist"} {
		empty, err := s.browseSearch(ctx, refs, query)
		must(t, err)
		if len(empty.rows) != 0 {
			t.Fatalf("non-filename query %q matched", query)
		}
	}
	// Neither cached listings nor blob contents are required for filename search.
	blobs := map[string]bool{}
	for _, row := range result.rows {
		var file File
		must(t, s.read(row.version.id, 'F', &file))
		for _, chunk := range file.ContentChunks() {
			blobs[chunk.Blob] = true
		}
	}
	for id := range blobs {
		must(t, os.Remove(s.object(id)))
	}
	must(t, os.RemoveAll(s.cacheDir))
	uncached, err := s.browseSearch(ctx, refs, "отчёт")
	must(t, err)
	if len(uncached.rows) != 3 {
		t.Fatal("uncached search changed results")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.browseSearch(cancelled, refs, "отчёт"); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestBrowseSearchUsesParsedFirstDatesAndMetadataIdentity(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	s := newStore(t, filepath.Join(root, "store"))
	name := filepath.Join(source, "report.txt")
	writeFile(t, name, []byte("contents"))
	original, err := s.backup(source)
	must(t, err)
	files, err := s.browseFiles(Reference{Session: original})
	must(t, err)
	var refs []Reference
	for _, date := range []string{"2026-01-01T00:00:00.9Z", "2026-01-01T00:00:00.1Z", "2026-01-01T01:00:00+02:00"} {
		session := Session{Directory: portable(source), Started: date, Files: []string{files[0].version.id}}
		data, err := encode(session)
		must(t, err)
		id := hash(data) + "S"
		must(t, s.put(id, data))
		refs = append(refs, Reference{Session: id, Started: date, Directory: session.Directory})
	}
	result, err := s.browseSearch(context.Background(), refs, "report")
	must(t, err)
	if len(result.rows) != 1 || result.rows[0].version.ref.Session != refs[2].Session {
		t.Fatal("earliest offset timestamp not retained")
	}
	result, err = s.browseSearch(context.Background(), refs[:2], "report")
	must(t, err)
	if result.rows[0].version.ref.Session != refs[1].Session {
		t.Fatal("first surviving fractional timestamp not retained")
	}
	info, err := os.Stat(name)
	must(t, err)
	modified := info.ModTime().Add(time.Hour)
	must(t, os.Chtimes(name, modified, modified))
	metadata, err := s.backup(source)
	must(t, err)
	all, err := s.browseReferences(nil)
	must(t, err)
	result, err = s.browseSearch(context.Background(), all, "report")
	must(t, err)
	if len(result.rows) != 2 || result.rows[0].version.ref.Session != metadata {
		t.Fatal("metadata change merged into unchanged version")
	}
}

func TestBrowseSearchRowWidths(t *testing.T) {
	v := browseVersion{ref: Reference{Session: strings.Repeat("a", 64) + "S", Started: "2026-01-01T00:00:00Z"}, path: "docs/nested/Отчёт.txt"}
	if got := browseSearchRow(v, 160); got != browseSearchLabel(v) {
		t.Fatalf("full row: %s", got)
	}
	for _, width := range []int{0, 10, 40, 60, 100} {
		if got := browseSearchRow(v, width); runewidth.StringWidth(got) > width {
			t.Fatalf("row exceeds %d: %s", width, got)
		}
	}
}

func TestBrowseLockedSession(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "report"), []byte("plain"))
	_, err := s.backup(source)
	must(t, err)
	s.crypto = encryptionRing(t, "secret")
	writeFile(t, filepath.Join(source, "report"), []byte("private"))
	locked, err := s.backup(source)
	must(t, err)
	refs, err := s.browseReferences(nil)
	must(t, err)
	s.cacheDir = ""
	s.index = nil
	s.crypto, err = objectcrypto.New(nil, nil, nil)
	must(t, err)
	calls := 0
	s.crypto.SetPrompt(func(objectcrypto.Profile, int) (string, error) { calls++; return "secret", nil })
	ctx := context.Background()
	var ref Reference
	for _, candidate := range refs {
		if candidate.Session == locked {
			ref = candidate
		}
	}
	batches := s.streamBrowseTree(ctx, []Reference{ref})
	batch := <-batches
	if !errors.Is(batch.err, objectcrypto.ErrKey) || calls != 0 {
		t.Fatalf("background err=%v prompts=%d", batch.err, calls)
	}
	if _, err := s.browseFiles(ref); err != nil || calls != 1 {
		t.Fatalf("foreground err=%v prompts=%d", err, calls)
	}
	if batch := <-s.streamBrowseTree(ctx, []Reference{ref}); batch.err != nil || len(batch.files) != 1 || calls != 1 {
		t.Fatalf("shared key batch=%v prompts=%d", batch, calls)
	}

	s.crypto, err = objectcrypto.New(nil, nil, nil)
	must(t, err)
	page, err := s.browseSearch(ctx, refs, "report")
	must(t, err)
	if len(page.rows) != 1 || page.rows[0].version.ref.Session == locked || page.searchSkipped != 1 {
		t.Fatalf("partial results %+v", page)
	}
	ui := browseUI{treeRoot: &browsePage{tree: newBrowseTree(true)}}
	if !strings.Contains(strings.Join(ui.statusLines(page), " "), "Skipped sessions: 1") {
		t.Fatal("missing skip status")
	}
	if _, err := s.browseSearch(ctx, []Reference{ref}, "report"); !errors.Is(err, objectcrypto.ErrKey) {
		t.Fatalf("all locked: %v", err)
	}

	calls = 0
	s.crypto.SetPrompt(func(objectcrypto.Profile, int) (string, error) {
		calls++
		if calls == 1 {
			return "", io.ErrClosedPipe
		}
		return "secret", nil
	})
	page, err = s.browseSearch(ctx, refs, "report")
	if page != nil || !errors.Is(err, io.ErrClosedPipe) || errors.Is(err, objectcrypto.ErrKey) || !objectcrypto.Unverified(err) || !strings.Contains(err.Error(), locked[:8]) {
		t.Fatalf("failed prompt: page=%v err=%v", page, err)
	}
	page, err = s.browseSearch(ctx, refs, "report")
	must(t, err)
	if calls != 2 || len(page.rows) != 2 || page.searchSkipped != 0 {
		t.Fatalf("prompt retry: calls=%d page=%+v", calls, page)
	}

	s.crypto, err = objectcrypto.New(nil, nil, nil)
	must(t, err)
	calls = 0
	s.crypto.SetPrompt(func(objectcrypto.Profile, int) (string, error) { calls++; return "", nil })
	for range 2 {
		page, err = s.browseSearch(ctx, refs, "report")
		must(t, err)
		if calls != 1 || len(page.rows) != 1 || page.searchSkipped != 1 {
			t.Fatalf("intentional skip: calls=%d page=%+v", calls, page)
		}
	}
}
