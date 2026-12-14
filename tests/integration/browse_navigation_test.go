package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the actual command loop on every platform, including hosts
// without expect. Check order so output from a previous page can't satisfy
// an assertion after Back, Tab or a failed comparison.
func TestBrowseNavigationAcrossViews(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "a.txt"), []byte("original line\n"))
	writeFile(t, filepath.Join(c.source, "b.txt"), []byte("other line\n"))
	c.ok("backup", "--comment", "test snapshot", c.source)
	session := c.ids('S')[0][:8]
	check := func(t *testing.T, keys string, steps ...string) {
		t.Helper()
		fixture := *c
		fixture.t = t
		out, err := fixture.commandInput(nil, keys, "browse")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		rest := strings.ReplaceAll(out, "\r", "")
		for _, step := range steps {
			_, tail, found := strings.Cut(rest, step)
			if !found {
				t.Fatalf("missing %q in remaining output:\n%s", step, rest)
			}
			rest = tail
		}
	}
	t.Run("calendar and tree", func(t *testing.T) {
		check(t, "hhhlll\n\t\thq", "test snapshot", "Sessions\n> ", "test snapshot", "Loading session…", "a.txt", "File tree", "test snapshot", "Sessions  ")
	})
	t.Run("filter search and restore", func(t *testing.T) {
		check(t, "\n/b.txt\nfa.txt\n\nrhhq", "> a.txt", "Filter: b.txt\n> b.txt", "Find files: a.txt", session+"/a.txt", "a.txt — text", "original line", "Restored ", "Find files: a.txt", "Filter: b.txt\n> b.txt")
		assertTree(t, filepath.Join(c.root, "hobalight_restore", session), map[string][]byte{"a.txt": []byte("original line\n")})
	})
	t.Run("compare after incompatible target", func(t *testing.T) {
		check(t, "d\nd\x1bdjd12dhq", "Base session", "Loading session…", "Select another session", "Base file", "Compare "+session+" -> "+session, "b.txt — diff", "b.txt — before", "original line", "b.txt — after", "other line", "b.txt — diff", "> b.txt")
	})
}
