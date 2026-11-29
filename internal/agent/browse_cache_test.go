package agent

import (
	"encoding/json"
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
	must(t, os.Remove(filepath.Join(s.cacheDir, id+".yaml")))
	sessionBytes := readFile(t, s.object(id))
	must(t, os.Remove(s.object(id)))
	must(t, os.WriteFile(s.browseCachePath(id, "parent/child"), []byte("broken"), 0600))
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
	must(t, os.WriteFile(s.browseCachePath(ref.Session, "child"), []byte("broken"), 0600))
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
	filename := s.browseCachePath(ref.Session, "")
	data := []byte(`{"format":1,"session":"` + ref.Session + `","directory":"","entries":[{"name":"../outside","id":"invalid"}]}`)
	must(t, os.WriteFile(filename, data, 0600))
	if _, err = s.readBrowseCache(ref, ""); err == nil {
		t.Fatal("accepted invalid cached path")
	}
}

func BenchmarkBrowseWarmDirectory(b *testing.B) {
	s := &Agent{cacheDir: b.TempDir()}
	ref := Reference{Session: strings.Repeat("a", 64) + "S"}
	cached := browseCachePage{Format: browseCacheFormat, Session: ref.Session, Directory: "parent", Entries: []browseCacheEntry{
		{Name: "child", Directory: true}, {Name: "one.txt", ID: strings.Repeat("b", 64) + "F"}, {Name: "two.txt", ID: strings.Repeat("c", 64) + "F"},
	}}
	filename := s.browseCachePath(ref.Session, "parent")
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		b.Fatal(err)
	}
	data, err := json.Marshal(cached)
	if err != nil {
		b.Fatal(err)
	}
	if err = os.WriteFile(filename, data, 0600); err != nil {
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
