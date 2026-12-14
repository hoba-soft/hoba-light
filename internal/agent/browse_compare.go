package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

type browseChange struct {
	path, mark    string
	before, after *browseVersion
}

type browseComparison struct {
	before, after Reference
	roots         string
	changes       map[string]*browseChange
	dirs          map[string]map[string]browseRow
}

type browseTarget struct {
	ref  Reference
	path string
	file *browseVersion
}

func (p *browsePage) target(row browseRow) *browseTarget {
	if p.comparison != nil || p.details != nil {
		return nil
	}
	if row.session != nil {
		return &browseTarget{ref: *row.session}
	}
	if row.directory != "" && p.session != nil {
		return &browseTarget{ref: *p.session, path: row.directory}
	}
	if v := p.rowVersion(row); v != nil {
		return &browseTarget{ref: v.ref, path: v.path, file: v}
	}
	return nil
}

func (a *browseTarget) kind() string {
	if a.file != nil {
		return "file"
	}
	if a.path != "" {
		return "directory"
	}
	return "session"
}

func (a *browseTarget) matches(b *browseTarget) bool {
	return b != nil && a.ref.Session == b.ref.Session && a.path == b.path && a.kind() == b.kind() && (a.file == nil || a.file.id == b.file.id)
}

func (s *Agent) compareSelection(ctx context.Context, a, b *browseTarget, rows, width int) (*browsePage, error) {
	if a.kind() != b.kind() {
		return nil, fmt.Errorf("Select another %s or press Esc to reset", a.kind())
	}
	if a.file != nil {
		c := &browseComparison{before: a.ref, after: b.ref}
		if a.path != b.path {
			c.roots = a.path + " -> " + b.path
		}
		change := &browseChange{path: b.path, mark: "~", before: a.file, after: b.file}
		return s.browseChangePreview(ctx, c, change, "diff", "", rows, width)
	}
	c, err := s.compareBrowseTrees(ctx, a, b)
	if err != nil {
		return nil, err
	}
	return &browsePage{comparison: c}, nil
}

// Use the same matching and metadata rules as the diff command, retaining only
// changed paths for navigation. File content is read when a file is opened.
func (s *Agent) compareBrowseTrees(ctx context.Context, left, right *browseTarget) (*browseComparison, error) {
	before, after := left.ref, right.ref
	a, err := s.buildDiffIndex(ctx, diffTarget{id: before.Session, path: left.path})
	if err != nil {
		return nil, err
	}
	defer a.close()
	b, err := s.buildDiffIndex(ctx, diffTarget{id: after.Session, path: right.path})
	if err != nil {
		return nil, err
	}
	defer b.close()
	c := &browseComparison{before: before, after: after, changes: map[string]*browseChange{}, dirs: map[string]map[string]browseRow{}}
	if left.path != "" {
		c.roots = left.path + "/ -> " + right.path + "/"
	}
	mixed := left.path == "" && ((len(a.session.Sources) == 0) != (len(b.session.Sources) == 0))
	err = walkDiffIndexes(ctx, a, b, mixed, func(x, y *diffEntry) error {
		if x != nil && y != nil && sameFileMetadata(x.File, y.File) {
			return nil
		}
		change := &browseChange{mark: "~"}
		version := func(e *diffEntry, ref Reference, session Session) (*browseVersion, error) {
			if e == nil {
				return nil, nil
			}
			relative, err := session.SessionPath(e.File.Path)
			return &browseVersion{ref: ref, id: e.ID, path: relative}, err
		}
		var err error
		change.before, err = version(x, before, a.session)
		if err != nil {
			return err
		}
		change.after, err = version(y, after, b.session)
		if err != nil {
			return err
		}
		switch {
		case x == nil:
			change.path, change.mark = y.Path, "+"
		case y == nil:
			change.path, change.mark = x.Path, "-"
		default:
			change.path = y.Path
		}
		c.changes[change.path] = change
		c.add(change)
		return nil
	})
	return c, err
}

func (c *browseComparison) add(change *browseChange) {
	name := change.path
	row := browseRow{label: change.mark + " " + path.Base(name), file: name}
	for name != "" {
		parent := browseParent(name)
		if c.dirs[parent] == nil {
			c.dirs[parent] = map[string]browseRow{}
		}
		key := path.Base(name)
		if row.directory != "" {
			key += "/"
		}
		if existing, ok := c.dirs[parent][key]; ok && existing.label[:1] != row.label[:1] {
			row.label = "~" + row.label[1:]
		}
		c.dirs[parent][key] = row
		name = parent
		row = browseRow{label: change.mark + " " + path.Base(name) + "/", directory: name}
	}
}

func (c *browseComparison) refresh(p *browsePage) {
	p.rows = p.rows[:0]
	for _, row := range c.dirs[p.dir] {
		p.rows = append(p.rows, row)
	}
	slices.SortFunc(p.rows, func(a, b browseRow) int {
		if (a.directory != "") != (b.directory != "") {
			if a.directory != "" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.label[2:], b.label[2:])
	})
	p.selected = min(p.selected, max(0, len(p.rows)-1))
}

func (s *Agent) browseChangePreview(ctx context.Context, c *browseComparison, change *browseChange, side, mode string, rows, width int) (*browsePage, error) {
	attach := func(p *browsePage) *browsePage {
		p.comparison, p.change, p.side = c, change, side
		return p
	}
	if side != "diff" {
		v := change.before
		if side == "after" {
			v = change.after
		}
		if v == nil {
			return attach(&browsePage{view: "absent", rows: []browseRow{{label: "(file absent " + side + ")"}}}), nil
		}
		p, err := s.browsePreview(ctx, v, mode, rows, width)
		if err != nil {
			return nil, err
		}
		return attach(p), nil
	}
	if mode == "" {
		mode = "auto"
	}
	// Spool diff output to disk so large files do not accumulate in UI memory.
	f, err := os.CreateTemp("", "hobalight-browse-diff-*")
	if err != nil {
		return nil, err
	}
	preview := &browseContent{spool: f, starts: []int64{0}, rows: max(1, rows), width: max(1, width), view: "text"}
	target := func(v *browseVersion) diffTarget {
		if v == nil {
			return diffTarget{empty: true}
		}
		return diffTarget{id: v.id}
	}
	writer := bufio.NewWriter(f)
	err = s.diffTargets(ctx, target(change.before), target(change.after), mode, writer)
	if err != nil {
		if ctx.Err() != nil {
			preview.close()
			return nil, ctx.Err()
		}
		// Keep metadata and the reason unavailable content cannot be compared visible.
		if _, writeErr := fmt.Fprintf(writer, "\nError: %v\n", err); writeErr != nil {
			preview.close()
			return nil, writeErr
		}
	}
	if err := writer.Flush(); err != nil {
		preview.close()
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		preview.close()
		return nil, err
	}
	preview.buffer = bufio.NewReaderSize(f, 512)
	lines, err := preview.readPage()
	if err != nil {
		preview.close()
		return nil, err
	}
	preview.cache = map[int][]browseRow{0: lines}
	if len(lines) == preview.rows {
		preview.starts = append(preview.starts, preview.offset)
	}
	return attach(&browsePage{view: mode, preview: preview, rows: lines}), nil
}
