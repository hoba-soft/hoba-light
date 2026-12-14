package agent

import (
	"bufio"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
)

func TestBrowseSourcePathsAndFilters(t *testing.T) {
	for _, tc := range []struct {
		session Session
		want    []string
	}{
		{Session{Directory: "/old/photos"}, []string{"/old/photos/"}},
		{Session{Directory: "/old", Source: "/old/report.txt"}, []string{"/old/report.txt"}},
		{Session{Sources: []model.SessionSource{{Path: "/docs", Status: "completed"}, {Path: "/file", Status: "failed"}}}, []string{"/docs", "/file"}},
	} {
		if got := browseSourcePaths(tc.session); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("sources %v, want %v", got, tc.want)
		}
	}
	a, b := Reference{Session: "old", Directory: "Configured sources"}, Reference{Session: "new"}
	page := &browsePage{baseRows: []browseRow{
		{label: "old session", session: &a, sources: []string{"/docs/Отчёт.txt", "/photos"}},
		{label: "new session", session: &b, sources: []string{"/work/Отчёт.txt"}},
	}}
	page.refresh()
	page.selected = 1
	page.filter = "отЧЁт WORK"
	page.refresh()
	if len(page.rows) != 1 || page.rows[0].session != &b || page.selected != 0 {
		t.Fatalf("filter lost selection: %+v", page)
	}
	page.filter = "docs отчёт"
	page.refresh()
	if len(page.rows) != 1 || len(page.rows[0].sources) != 1 || page.rows[0].sources[0] != "/docs/Отчёт.txt" {
		t.Fatalf("source filter: %+v", page.rows)
	}
	page.filter = "missing"
	page.refresh()
	if len(page.rows) != 0 {
		t.Fatal("no-match filter retained rows")
	}
	page.filter = ""
	page.refresh()
	if len(page.rows) != 2 || len(page.rows[0].sources) != 2 {
		t.Fatal("filter destroyed source rows")
	}
	if first := browseFirstRow(page.rows, 1, 3, true); first != 1 {
		t.Fatalf("selected session scrolled out: %d", first)
	}
	if first := browseFirstRow(page.rows, 1, 6, true); first != 0 {
		t.Fatalf("unnecessary empty viewport: %d", first)
	}
}

func TestBrowseQueryInputKeepsNavigationLettersAndUnicode(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("hjkltq/Отчёт\x7fт\r"))
	e := &browseEntry{}
	for {
		key, err := readBrowseKey(reader)
		must(t, err)
		apply, cancel := e.key(key)
		if cancel {
			t.Fatal("letters cancelled query")
		}
		if apply {
			break
		}
	}
	if e.text != "hjkltq/Отчёт" {
		t.Fatalf("query %q", e.text)
	}
	e.key("clear")
	if e.text != "" {
		t.Fatal("Ctrl-U did not clear query")
	}
	if _, cancel := e.key("escape"); !cancel {
		t.Fatal("Escape did not cancel")
	}
	if browseNavigationKey("j") != "down" || browseNavigationKey("escape") != "back" {
		t.Fatal("navigation shortcuts changed")
	}
}

func TestBrowseSourceHeaders(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "docs", "Отчёт.txt"), []byte("old report"))
	writeFile(t, filepath.Join(source, "other", "Отчёт.txt"), []byte("other report"))
	old, err := s.backup(source)
	must(t, err)
	writeFile(t, filepath.Join(source, "docs", "Отчёт.txt"), []byte("new report"))
	_, err = s.backup(source)
	must(t, err)
	sourcePaths := map[string][]string{}
	_, err = s.browseReferences(nil, func(ref Reference, session Session) { sourcePaths[ref.Session] = browseSourcePaths(session) })
	must(t, err)
	if len(sourcePaths[old]) != 1 || sourcePaths[old][0] != portable(source)+"/" {
		t.Fatal(sourcePaths)
	}
	// Combined and single-file sources must come from the archived session header,
	// including when the ordinary reference cache already exists.
	single, err := s.backup(filepath.Join(source, "docs", "Отчёт.txt"))
	must(t, err)
	_, err = s.runBackup([]config.Source{{Path: source}, {Path: filepath.Join(source, "docs", "Отчёт.txt")}}, "", "", io.Discard, io.Discard, nil)
	must(t, err)
	_, err = s.browseReferences(nil, func(ref Reference, session Session) { sourcePaths[ref.Session] = browseSourcePaths(session) })
	must(t, err)
	if sourcePaths[single][0] != portable(filepath.Join(source, "docs", "Отчёт.txt")) {
		t.Fatal("single file source lost")
	}
	found := false
	for _, paths := range sourcePaths {
		if len(paths) == 2 && paths[0] == portable(source) {
			found = true
		}
	}
	if !found {
		t.Fatal("combined source roots lost")
	}
}

func TestBrowseFilterRebuildsTreeAndComparisonRows(t *testing.T) {
	tree := newBrowseTree(false)
	tree.add([]browseFile{{version: browseVersion{path: "docs/a.txt", id: "a"}}, {version: browseVersion{path: "docs/b.txt", id: "b"}}})
	page := &browsePage{tree: tree, dir: "docs", filter: "b.txt"}
	page.refresh()
	if len(page.rows) != 1 || page.selectedVersion().id != "b" {
		t.Fatal("filtered tree selected wrong file")
	}
	page.filter = ""
	page.refresh()
	if len(page.rows) != 2 || page.selectedVersion().id != "b" {
		t.Fatal("clearing filter lost selected file")
	}
	c := &browseComparison{changes: map[string]*browseChange{}, dirs: map[string]map[string]browseRow{}}
	for _, name := range []string{"docs/a.txt", "docs/b.txt"} {
		change := &browseChange{path: name, mark: "~", after: &browseVersion{id: name, path: name}}
		c.changes[name] = change
		c.add(change)
	}
	page = &browsePage{comparison: c, dir: "docs", filter: "b.txt"}
	page.refresh()
	if len(page.rows) != 1 || page.selectedVersion().id != "docs/b.txt" {
		t.Fatal("comparison filter lost file version")
	}
	page.filter = ""
	page.refresh()
	if len(page.rows) != 2 {
		t.Fatal("filter mutated comparison tree")
	}
}

func TestBrowseSourcePaging(t *testing.T) {
	sources := []string{"one", "two", "three", "four", "five", "six"}
	first := browseSourceWindow(browseSourceTree(sources), 0, 4)
	last := browseSourceWindow(browseSourceTree(sources), 4, 4)
	if len(first) != 4 || !strings.Contains(first[3], "3 more lines") {
		t.Fatalf("missing overflow hint: %v", first)
	}
	if len(last) != 3 || last[2] != "└─ two" || !strings.Contains(last[0], "4 earlier") {
		t.Fatalf("last sources unavailable: %v", last)
	}
	for _, sequence := range []string{"\x1b[5~", "\x1b[6~"} {
		key, err := readBrowseKey(bufio.NewReader(strings.NewReader(sequence)))
		must(t, err)
		if key != "pageup" && key != "pagedown" {
			t.Fatalf("paging key %q", key)
		}
	}
}

func TestBrowseSourceTreeSharesPrefixes(t *testing.T) {
	for _, tc := range []struct{ paths, want []string }{
		{[]string{"/home/me/docs/report.txt", "/home/me/docs/notes.txt", "/home/me/photos"}, []string{"└─ /home/me/", "   ├─ docs/", "   │  ├─ notes.txt", "   │  └─ report.txt", "   └─ photos"}},
		{[]string{"/home/me", "/home/me/docs/report.txt"}, []string{"└─ /home/me/", "   └─ docs/report.txt"}},
		{[]string{"C:/Users/me/a", "C:/Users/me/b"}, []string{"└─ C:/Users/me/", "   ├─ a", "   └─ b"}},
		{[]string{"//server/share/a", "//server/share/b"}, []string{"└─ //server/share/", "   ├─ a", "   └─ b"}},
		{[]string{"/"}, []string{"└─ /"}},
	} {
		if got := browseSourceTree(tc.paths); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("tree for %v:\n%v\nwant %v", tc.paths, got, tc.want)
		}
	}
}

func TestBrowseSourceDisplayModeSurvivesFiltering(t *testing.T) {
	page := &browsePage{}
	if page.sourcesVisible(false) {
		t.Fatal("default mode should be compact")
	}
	if !page.sourcesVisible(true) {
		t.Fatal("filter entry must expand sources")
	}
	page.filter = "docs"
	if !page.sourcesVisible(false) {
		t.Fatal("applied filter must expand sources")
	}
	page.filter = ""
	if page.sourcesVisible(false) {
		t.Fatal("clearing filter changed compact preference")
	}
	page.showSources = true
	page.filter = "docs"
	page.filter = ""
	if !page.sourcesVisible(false) {
		t.Fatal("clearing filter lost expanded preference")
	}
}

func TestBrowseFilterMatchesFullCommentAndSourceTogether(t *testing.T) {
	ref := Reference{Session: "one", Comment: strings.Repeat("long comment ", 30) + "Заметка"}
	other := Reference{Session: "two", Comment: "another backup"}
	page := &browsePage{baseRows: []browseRow{
		{label: "date only", session: &ref, sources: []string{"/work/docs", "/photos"}},
		{label: "date only", session: &other, sources: []string{"/work/docs"}},
	}, filter: "ЗАМЕТКА"}
	page.refresh()
	if len(page.rows) != 1 || page.rows[0].session != &ref || len(page.rows[0].sources) != 2 {
		t.Fatal("full comment did not match independently of display label")
	}
	page.filter = "docs заметка"
	page.refresh()
	if len(page.rows) != 1 || len(page.rows[0].sources) != 1 || page.rows[0].sources[0] != "/work/docs" {
		t.Fatal("name and comment terms must match together")
	}
	page.filter = ""
	page.refresh()
	if len(page.rows) != 2 {
		t.Fatal("comment filter changed base list")
	}
	version := browseVersion{ref: ref, path: "report.txt", id: "file"}
	page = &browsePage{baseRows: []browseRow{{label: "report.txt", version: &version}}, filter: "report заметка"}
	page.refresh()
	if len(page.rows) != 1 || page.selectedVersion() != &version {
		t.Fatal("version comment not matched")
	}
}

func TestBrowseEscapeResetsTransientStateBeforeNavigation(t *testing.T) {
	parent := &browsePage{filter: "parent"}
	results := &browsePage{filter: "query", searchQuery: "report", sourceOffset: 3}
	pages := []*browsePage{parent, results}
	if !resetBrowseState(pages) {
		t.Fatal("active states were not reset")
	}
	if results.filter != "" || results.sourceOffset != 0 {
		t.Fatal("transient state remained")
	}
	if parent.filter != "parent" || results.searchQuery != "report" {
		t.Fatal("clearing filter should retain search and parent list")
	}
	if resetBrowseState(pages) {
		t.Fatal("second Escape should navigate back from search")
	}
}

func TestBrowseVersionSelectionIdentity(t *testing.T) {
	const file = "root/docs/report"
	version := func(id, session, path string) browseVersion {
		return browseVersion{id: id, path: path, ref: Reference{Session: session, Comment: "visible"}}
	}
	a := version("A", "old", "report")
	b := version("B", "middle", "report")
	promoted := version("A", "new", "docs/report")
	for _, filter := range []string{"", "visible"} {
		tree := newBrowseTree(true)
		tree.versions[file] = []browseVersion{b, a}
		page := browsePage{tree: tree, file: file, filter: filter, selected: 1}
		page.refresh()
		tree.versions[file] = []browseVersion{promoted, b}
		page.refresh()
		if got := page.selectedVersion(); got == nil || got.ref.Session != "new" || got.path != promoted.path {
			t.Fatalf("combined selection filter %q: %+v", filter, got)
		}
		// Other lists can deliberately contain the same object from distinct sessions.
		other := version("A", "other", "report")
		list := browsePage{baseRows: []browseRow{{version: &a}, {version: &other}}, filter: filter, selected: 1}
		list.refresh()
		list.baseRows[0], list.baseRows[1] = list.baseRows[1], list.baseRows[0]
		list.refresh()
		if list.selectedVersion() != &other {
			t.Fatalf("session selection filter %q: %+v", filter, list.selectedVersion())
		}
	}
}
