package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowseCompareSessionsAndVersions(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "folder", "changed"), []byte("old contents\n"))
	writeFile(t, filepath.Join(source, "removed"), []byte("removed contents\n"))
	writeFile(t, filepath.Join(source, "unchanged"), []byte("same\n"))
	old, err := s.backup(source)
	must(t, err)
	writeFile(t, filepath.Join(source, "folder", "changed"), []byte("new contents\n"))
	must(t, os.Remove(filepath.Join(source, "removed")))
	writeFile(t, filepath.Join(source, "added"), []byte("added contents\n"))
	newer, err := s.backup(source)
	must(t, err)
	ctx := context.Background()
	before, after := Reference{Session: old}, Reference{Session: newer}
	c, err := compareSessions(s, ctx, before, after)
	must(t, err)
	if len(c.changes) != 3 {
		t.Fatalf("changes: %+v", c.changes)
	}
	for name, mark := range map[string]string{"folder/changed": "~", "removed": "-", "added": "+"} {
		change := c.changes[name]
		if change == nil || change.mark != mark {
			t.Fatalf("%s: %+v", name, change)
		}
	}
	p := &browsePage{comparison: c}
	p.refresh()
	if p.rows[0].label != "~ folder/" {
		t.Fatalf("rows: %+v", p.rows)
	}
	p.selected = 1
	if p.selectedVersion().ref.Session != newer {
		t.Fatal("added should restore after")
	}
	p.selected = 2
	if p.selectedVersion().ref.Session != old {
		t.Fatal("removed should restore before")
	}
	for _, tc := range []struct{ name, side, mode, want string }{
		{"folder/changed", "before", "text", "old contents"},
		{"folder/changed", "after", "text", "new contents"},
		{"folder/changed", "diff", "text", "Content (text):"},
		{"folder/changed", "diff", "hex", "Content (hex):"},
		{"removed", "before", "text", "removed contents"},
		{"removed", "after", "", "(file absent after)"},
		{"added", "before", "", "(file absent before)"},
		{"added", "after", "text", "added contents"},
		{"added", "diff", "text", "added contents"},
		{"removed", "diff", "text", "removed contents"},
	} {
		t.Run(tc.name+"/"+tc.side+"/"+tc.mode, func(t *testing.T) {
			view, err := s.browseChangePreview(ctx, c, c.changes[tc.name], tc.side, tc.mode, 40, 100)
			must(t, err)
			var spool string
			if view.preview != nil && view.preview.spool != nil {
				spool = view.preview.spool.Name()
			}
			var lines []string
			for _, row := range view.rows {
				lines = append(lines, row.label)
			}
			if !strings.Contains(strings.Join(lines, "\n"), tc.want) {
				t.Fatalf("preview: %s", strings.Join(lines, "\n"))
			}
			if view.details != nil {
				restored, err := s.restoreWithContext(ctx, view.details.ref.Session, view.details.path, filepath.Join(root, tc.name+tc.side), view.details.id, os.Stderr)
				must(t, err)
				if !strings.Contains(string(readFile(t, restored.target)), tc.want) {
					t.Fatal("restored wrong side")
				}
			}
			if view.preview != nil {
				view.preview.close()
			}
			if spool != "" {
				if _, err := os.Stat(spool); !os.IsNotExist(err) {
					t.Fatal("diff spool leaked")
				}
			}
		})
	}
	reversed, err := compareSessions(s, ctx, after, before)
	must(t, err)
	if reversed.changes["added"].mark != "-" || reversed.changes["removed"].mark != "+" {
		t.Fatal("base direction ignored")
	}
	equal, err := compareSessions(s, ctx, before, before)
	must(t, err)
	if len(equal.changes) != 0 {
		t.Fatal("same session has changes")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := compareSessions(s, cancelled, before, after); err == nil {
		t.Fatal("cancel ignored")
	}
}

func TestBrowseDiffScrollAndCleanup(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte(strings.Repeat("before\n", 100)+"old end\n"))
	old, err := s.backup(source)
	must(t, err)
	writeFile(t, filepath.Join(source, "file"), []byte(strings.Repeat("after\n", 100)+"new end\n"))
	newer, err := s.backup(source)
	must(t, err)
	ctx := context.Background()
	c, err := compareSessions(s, ctx, Reference{Session: old}, Reference{Session: newer})
	must(t, err)
	p, err := s.browseChangePreview(ctx, c, c.changes["file"], "diff", "text", 8, 60)
	must(t, err)
	defer p.preview.close()
	first := p.rows[0].label
	found := false
	for i := 0; i < 230; i++ {
		must(t, s.scrollBrowsePreview(ctx, p, 1, 8))
		for _, r := range p.rows {
			if strings.Contains(r.label, "new end") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("diff end unavailable")
	}
	for i := 0; i < 230; i++ {
		must(t, s.scrollBrowsePreview(ctx, p, -1, 8))
	}
	if p.rows[0].label != first {
		t.Fatal("cannot scroll back to beginning")
	}
	if len(p.preview.cache) > 3 {
		t.Fatal("unbounded preview cache")
	}
}

func TestBrowseCompareMetadataAndUnavailableContent(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	name := filepath.Join(source, "file")
	writeFile(t, name, []byte("same content\n"))
	old, err := s.backup(source)
	must(t, err)
	info, err := os.Stat(name)
	must(t, err)
	changedTime := info.ModTime().Add(time.Hour)
	must(t, os.Chtimes(name, changedTime, changedTime))
	newer, err := s.backup(source)
	must(t, err)
	ctx := context.Background()
	c, err := compareSessions(s, ctx, Reference{Session: old}, Reference{Session: newer})
	must(t, err)
	change := c.changes["file"]
	if change == nil || change.mark != "~" {
		t.Fatal("metadata-only change missing")
	}
	preview, err := s.browseChangePreview(ctx, c, change, "diff", "text", 40, 100)
	must(t, err)
	lines := func(p *browsePage) string {
		var out strings.Builder
		for _, row := range p.rows {
			out.WriteString(row.label + "\n")
		}
		return out.String()
	}
	if !strings.Contains(lines(preview), "No content changes.") {
		t.Fatal(lines(preview))
	}
	preview.preview.close()
	// A missing blob must yield a readable error, and switching sides remains usable.
	var file File
	must(t, s.read(change.after.id, 'F', &file))
	must(t, os.Remove(s.object(file.ContentChunks()[0].Blob)))
	added := &browseChange{path: "file", mark: "+", after: change.after}
	preview, err = s.browseChangePreview(ctx, c, added, "diff", "text", 40, 100)
	must(t, err)
	if !strings.Contains(lines(preview), "Error:") {
		t.Fatal("content failure hidden")
	}
	preview.preview.close()
	absent, err := s.browseChangePreview(ctx, c, added, "before", "", 40, 100)
	must(t, err)
	if absent.selectedVersion() != nil {
		t.Fatal("absent side is restorable")
	}
}

func compareSessions(s *Agent, ctx context.Context, a, b Reference) (*browseComparison, error) {
	return s.compareBrowseTrees(ctx, &browseTarget{ref: a}, &browseTarget{ref: b})
}
