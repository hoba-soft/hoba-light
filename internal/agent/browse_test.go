package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestBrowseHeaderDoesNotDecodeFileListing(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	id, err := s.backup(source)
	must(t, err)

	cacheExec(t, s, "UPDATE objects SET hash='invalid'")
	must(t, os.Remove(s.object(id)))
	if ref, _, ok := s.browseSessionHeader(id); !ok || ref.Session != id || ref.Files != nil {
		t.Fatalf("opening screen must be able to read the header alone: %+v", ref)
	}
}

func TestBrowseCombinedTreeDisplaysOriginalRoots(t *testing.T) {
	tree := newBrowseTree(true)
	tree.add([]browseFile{
		{treePath: "root/Users/example/file.txt"},
		{treePath: "drive/C/Users/example/file.txt"},
		{treePath: "drive/D/Documents/file.txt"},
	})
	page := &browsePage{tree: tree}
	page.refresh()
	want := []string{"/", `C:\`, `D:\`}
	if len(page.rows) != len(want) {
		t.Fatalf("unexpected roots: %+v", page.rows)
	}
	for i, label := range want {
		if page.rows[i].label != label {
			t.Errorf("root %d: got %q, want %q", i, page.rows[i].label, label)
		}
	}
	if got := browseAbsolutePath("drive/C/Users/example"); got != `C:\Users\example` {
		t.Errorf("unexpected Windows breadcrumb: %q", got)
	}
}

func TestBrowseTreeStreamsSessionsAndCombinesFileVersions(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	file := filepath.Join(source, "one")
	writeFile(t, file, []byte("one"))
	old, err := s.backup(source)
	must(t, err)
	writeFile(t, file, []byte("new content"))
	writeFile(t, filepath.Join(source, "two"), []byte("two"))
	newer, err := s.backup(source)
	must(t, err)
	refs, err := s.browseReferences(nil)
	must(t, err)
	if len(refs) != 2 || refs[0].Session != newer || refs[1].Session != old {
		t.Fatalf("unexpected session order: %+v", refs)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := s.streamBrowseTree(ctx, refs)
	tree := newBrowseTree(true)
	first := <-updates
	must(t, first.err)
	tree.add(first.files)
	name, err := model.TreePath(portable(file))
	must(t, err)
	if len(tree.versions[name]) != 1 || tree.versions[name][0].ref.Session != newer {
		t.Fatal("first batch should be usable before later sessions are merged")
	}
	page := browsePage{tree: tree, dir: browseParent(name), selected: 1}
	page.refresh()
	selected := page.rows[page.selected].file
	second := <-updates
	must(t, second.err)
	tree.add(second.files)
	page.refresh()
	if len(tree.versions[name]) != 2 || page.rows[page.selected].file != selected {
		t.Fatal("progressive update lost a version or moved the selected row")
	}
	if _, ok := <-updates; ok {
		t.Fatal("tree load should have completed")
	}
}

func TestBrowseTreeUnlockFromCalendar(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	file := filepath.Join(source, "report")
	s.crypto = encryptionRing(t, "first")
	writeFile(t, file, []byte("original"))
	old, err := s.backup(source)
	must(t, err)
	writeFile(t, file, []byte("intervening version"))
	middle, err := s.backup(source)
	must(t, err)
	// The newest session reuses the oldest file ID under a different session key.
	var repeated Session
	must(t, s.read(old, 'S', &repeated))
	repeated.Started = time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	s.crypto = encryptionRing(t, "second", "first")
	saved, err := s.publishBackupSession(repeated)
	must(t, err)
	locked := saved.id
	// Leave only the encrypted session's calendar header in the index.
	cacheExec(t, s, "DELETE FROM entries WHERE sid=(SELECT sid FROM sessions WHERE hash=?)", locked)
	cacheExec(t, s, "UPDATE sessions SET count=-1 WHERE hash=?", locked)
	s.crypto, err = objectcrypto.New([]string{"first"}, nil, nil)
	must(t, err)
	calls := 0
	s.crypto.SetPrompt(func(objectcrypto.Profile, int) (string, error) { calls++; return "second", nil })
	refs, err := s.browseReferences(nil)
	must(t, err)
	if len(refs) != 3 || refs[0].Session != locked || refs[1].Session != middle || refs[2].Session != old {
		t.Fatalf("unexpected references: %v", refs)
	}
	output, err := os.CreateTemp(root, "frames")
	must(t, err)
	defer output.Close()
	day := &browsePage{calendarLevel: true, day: true, baseRows: []browseRow{{session: &refs[0]}, {session: &refs[1]}}}
	tree := &browsePage{tree: newBrowseTree(true)}
	b := browseUI{agent: s, refs: refs, output: output, pages: []*browsePage{day}, treeRoot: tree}
	ctx := t.Context()
	key := func(k string) {
		_, err := b.handleKey(ctx, k)
		must(t, err)
		must(t, b.draw(false))
	}
	drain := func() {
		for b.updates != nil {
			batch, ok := <-b.updates
			b.treeBatch(ctx, batch, ok)
		}
		must(t, b.draw(false))
	}
	name, err := model.TreePath(portable(file))
	must(t, err)
	key("tree")
	// Return while the initial scan is still in flight. One silent retry
	// must finish even when the calendar has not supplied a key yet.
	batch, ok := <-b.updates
	b.treeBatch(ctx, batch, ok)
	initial := b.updates
	key("tree")
	key("tree")
	if b.updates != initial || !b.retryLocked {
		t.Fatal("overlapping or missing retry")
	}
	drain()
	if calls != 0 || len(tree.tree.versions[name]) != 2 || displayClip(strings.Join(b.statusLines(tree), " "), 44) != "Locked sessions: 1. Unlock in calendar (Tab)" {
		t.Fatalf("before unlock prompts=%d status=%v versions=%v", calls, b.statusLines(tree), tree.tree.versions[name])
	}
	key("tree")
	key("open")
	if calls != 1 || b.current().session == nil {
		t.Fatalf("unlock prompts=%d message=%s", calls, b.message)
	}
	key("tree")
	if b.loaded != 2 || b.complete {
		t.Fatalf("retry progress %d complete=%v", b.loaded, b.complete)
	}
	// Select the old copy before the retry promotes it past the middle version.
	page := &browsePage{tree: tree.tree, file: name, filter: "report"}
	b.pages = append(b.pages, page)
	page.refresh()
	key("down")
	if v := page.selectedVersion(); page.selected != 1 || v == nil || v.ref.Session != old {
		t.Fatalf("before retry: %+v", v)
	}
	drain()
	if v := page.selectedVersion(); page.selected != 0 || v == nil || v.ref.Session != locked || v.id != repeated.Files[0] {
		t.Fatalf("after retry: %+v", v)
	}
	versions := tree.tree.versions[name]
	if calls != 1 || len(versions) != 2 || versions[0].ref.Session != locked || versions[1].ref.Session != middle || len(b.statusLines(tree)) != 0 || b.loaded != 3 {
		t.Fatalf("after unlock prompts=%d status=%v versions=%v", calls, b.statusLines(tree), versions)
	}
	fullyUnlocked := newBrowseTree(true)
	for batch := range s.streamBrowseTree(ctx, refs) {
		must(t, batch.err)
		fullyUnlocked.add(batch.files)
	}
	if !reflect.DeepEqual(tree.tree.versions, fullyUnlocked.versions) {
		t.Fatalf("late unlock %v differs from full scan %v", versions, fullyUnlocked.versions[name])
	}
	key("open")
	defer b.current().closePreview()
	v := b.current().details
	if v == nil || v.ref.Session != locked || v.id != repeated.Files[0] {
		t.Fatalf("preview source %+v: %s", v, b.message)
	}
	result, err := s.restoreWithContext(ctx, v.ref.Session, v.path, filepath.Join(root, "restored"), v.id, io.Discard)
	must(t, err)
	if got := string(readFile(t, result.target)); got != "original" {
		t.Fatalf("restored %q", got)
	}
	key("tree")
	key("tree")
	if b.updates != nil {
		t.Fatal("retried readable sessions")
	}
}
