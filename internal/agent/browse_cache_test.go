package agent

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowseCacheLoadsOnlyRequestedDirectory(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "parent", "child", "one.txt"), []byte("one"))
	writeFile(t, filepath.Join(source, "parent", "two.txt"), []byte("two"))
	id, err := s.backup(source)
	must(t, err)
	refs, err := s.browseReferences(nil, func(Reference, Session) {})
	must(t, err)
	ref := refs[0]
	page, err := s.browseSessionPage(ref, "")
	must(t, err)
	page.refresh()
	if len(page.rows) != 1 || page.rows[0].directory != "parent" || page.tree != nil {
		t.Fatalf("bad root: %+v", page)
	}
	// The next page must not read the flat listing, session object or siblings.

	sessionBytes := readFile(t, s.object(id))
	must(t, os.Remove(s.object(id)))
	cacheExec(t, s, "UPDATE paths SET name='../broken' WHERE parent='parent/child'")
	page, err = s.browseSessionPage(ref, "parent")
	must(t, err)
	page.refresh()
	if len(page.rows) != 2 || page.rows[0].directory != "parent/child" || page.rows[1].file != "parent/two.txt" {
		t.Fatalf("bad children: %+v", page.rows)
	}
	page.selected = 1
	if v := page.selectedVersion(); v == nil || v.path != "parent/two.txt" || v.ref.Session != id {
		t.Fatalf("bad restore selection: %+v", v)
	}
	page.filter = "two"
	page.refresh()
	if len(page.rows) != 1 || page.rows[0].file != "parent/two.txt" {
		t.Fatal("filter failed")
	}
	// Session list headers and source trees are also independent of full objects.
	if _, _, ok := s.browseSessionHeader(id); !ok {
		t.Fatal("missing compact header")
	}
	must(t, os.WriteFile(s.object(id), sessionBytes, 0600))
	calls := 0
	refs, err = s.browseReferences(nil, func(_ Reference, session Session) {
		calls++
		if len(browseSourcePaths(session)) == 0 {
			t.Fatal("lost sources")
		}
	})
	must(t, err)
	if calls != 1 || len(refs) != 1 {
		t.Fatal("header cache was not used")
	}
}

func TestBrowseCacheRebuildAndUnavailableCache(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "child", "file"), []byte("data"))
	_, err := s.backup(source)
	must(t, err)
	refs, err := s.browseReferences(nil)
	must(t, err)
	ref := refs[0]
	_, err = s.browseSessionPage(ref, "")
	must(t, err)
	cacheExec(t, s, "UPDATE objects SET hash='broken'")
	page, err := s.browseSessionPage(ref, "child")
	must(t, err)
	page.refresh()
	if len(page.rows) != 1 || page.selectedVersion() == nil {
		t.Fatal("corrupt page did not rebuild")
	}
	oldCache := s.cacheDir
	s.cacheDir = filepath.Join(root, "not-a-directory")
	must(t, os.WriteFile(s.cacheDir, []byte("blocked"), 0600))
	page, err = s.browseSessionPage(ref, "")
	must(t, err)
	page.refresh()
	if page.tree == nil || len(page.rows) != 1 {
		t.Fatal("unavailable cache prevented navigation")
	}
	s.cacheDir = oldCache
}

func TestBrowseCacheRejectsInvalidEntries(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	_, err := s.backup(source)
	must(t, err)
	refs, err := s.browseReferences(nil)
	must(t, err)
	ref := refs[0]
	_, err = s.browseSessionPage(ref, "")
	must(t, err)
	cacheExec(t, s, "UPDATE paths SET name='../outside'")
	if _, err = s.readBrowseCache(ref, ""); err == nil {
		t.Fatal("accepted invalid cached path")
	}
}

func BenchmarkBrowseWarmDirectory(b *testing.B) {
	s := &Agent{cacheDir: b.TempDir()}
	db, err := s.connectIndex()
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	s.index = func() (*sql.DB, error) { return db, nil }
	ref := Reference{Session: strings.Repeat("a", 64) + "S"}
	session := Session{Directory: "/root", Started: "2026-01-01T00:00:00Z"}
	files := []ReferenceFile{{ID: strings.Repeat("a", 64) + "F", Path: "parent/child/test"}, {ID: strings.Repeat("b", 64) + "F", Path: "parent/one.txt"}, {ID: strings.Repeat("c", 64) + "F", Path: "parent/two.txt"}}
	for i := 0; i < 20000; i++ {
		files = append(files, ReferenceFile{ID: fmt.Sprintf("%064xF", i), Path: fmt.Sprintf("other/%d/%d", i/10, i)})
	}
	ref.Files = &files
	if err := s.saveListing(ref, session); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		page, err := s.browseSessionPage(ref, "parent")
		if err != nil {
			b.Fatal(err)
		}
		page.refresh()
	}
}
