package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func TestBrowseHeaderDoesNotDecodeFileListing(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	id, err := s.backup(source)
	must(t, err)

	filename := filepath.Join(s.cacheDir, id+".yaml")
	before, _, ok := strings.Cut(string(readFile(t, filename)), "files:")
	if !ok {
		t.Fatal("fixture did not write a cached listing")
	}
	writeFile(t, filename, []byte(before+"files: [invalid\n"))
	must(t, os.Remove(s.object(id)))
	if ref, ok := s.browseCachedHeader(id); !ok || ref.Session != id || ref.Files != nil {
		t.Fatalf("opening screen must be able to read the header alone: %+v", ref)
	}
}

func TestBrowseCombinedTreeDisplaysOriginalRoots(t *testing.T) {
	tree := newBrowseTree()
	tree.combined = true
	tree.add([]browseFile{
		{treePath: "root/Users/example/file.txt"},
		{treePath: "drive/C/Users/example/file.txt"},
		{treePath: "drive/D/Documents/file.txt"},
	}, true)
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
	tree := newBrowseTree()
	first := <-updates
	must(t, first.err)
	tree.add(first.files, true)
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
	tree.add(second.files, true)
	page.refresh()
	if len(tree.versions[name]) != 2 || page.rows[page.selected].file != selected {
		t.Fatal("progressive update lost a version or moved the selected row")
	}
	if _, ok := <-updates; ok {
		t.Fatal("tree load should have completed")
	}
}
