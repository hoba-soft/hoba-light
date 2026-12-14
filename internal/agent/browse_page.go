package agent

import (
	"path"
	"slices"
	"strings"
)

type browseRow struct {
	calendar               *browsePage
	sourceLines            []string
	sources                []string
	label, directory, file string
	session                *Reference
	version                *browseVersion
}

type browsePage struct {
	calendarLevel bool
	day           bool
	searchQuery   string
	searchSkipped int
	showSources   bool
	sourceOffset  int
	baseRows      []browseRow
	filter        string
	comparison    *browseComparison
	change        *browseChange
	side          string
	title         string
	dir           string
	file          string
	tree          *browseTree
	rows          []browseRow
	selected      int
	details       *browseVersion
	view          string
	session       *Reference
	preview       *browseContent
}

type browseTree struct {
	dirs      map[string]map[string]browseRow
	versions  map[string][]browseVersion
	positions map[string]map[string]int
	order     map[string]int
	combined  bool
}

func newBrowseTree(combined bool) *browseTree {
	return &browseTree{
		combined:  combined,
		dirs:      make(map[string]map[string]browseRow),
		versions:  make(map[string][]browseVersion),
		positions: make(map[string]map[string]int),
	}
}

func (t *browseTree) add(files []browseFile) {
	for _, f := range files {
		name := f.version.path
		if t.combined {
			name = f.treePath
		}
		positions := t.positions[name]
		if positions == nil {
			positions = make(map[string]int)
			t.positions[name] = positions
		}
		versions := t.versions[name]
		i, duplicate := positions[f.version.id]
		if duplicate {
			// A retry can reveal a more recent restore address for the same object.
			if t.order == nil || t.order[f.version.ref.Session] >= t.order[versions[i].ref.Session] {
				continue
			}
		} else {
			i = len(versions)
			versions = append(versions, f.version)
		}
		for t.order != nil && i > 0 && t.order[f.version.ref.Session] < t.order[versions[i-1].ref.Session] {
			versions[i] = versions[i-1]
			positions[versions[i].id] = i
			i--
		}
		versions[i] = f.version
		positions[f.version.id] = i
		t.versions[name] = versions
		if duplicate {
			continue
		}
		entry := browseRow{label: path.Base(name), file: name}
		for name != "" {
			parent := browseParent(name)
			if t.dirs[parent] == nil {
				t.dirs[parent] = make(map[string]browseRow)
			}
			if _, ok := t.dirs[parent][entry.label]; ok {
				break
			}
			t.dirs[parent][entry.label] = entry
			name = parent
			entry = browseRow{label: path.Base(name) + "/", directory: name}
		}
	}
}

func browseParent(name string) string {
	parent := path.Dir(name)
	if parent == "." {
		return ""
	}
	return parent
}

func browseSessionLabel(ref Reference) string {
	label := path.Base(browseDatePath(ref)) + commentSuffix(ref.Comment)
	switch ref.Status {
	case sessionFailed:
		label += "  [failed]"
	case sessionCompletedWithErrors:
		label += "  [incomplete]"
	}
	return label
}

func (p *browsePage) refreshRows() {
	if p.baseRows != nil {
		p.rows = append(p.rows[:0], p.baseRows...)
		return
	}
	if p.comparison != nil && p.change == nil {
		p.comparison.refresh(p)
		return
	}
	if p.tree == nil {
		return
	}
	var selected browseRow
	if p.selected < len(p.rows) {
		selected = p.rows[p.selected]
	}
	p.rows = p.rows[:0]
	if p.file != "" {
		for _, version := range p.tree.versions[p.file] {
			p.rows = append(p.rows, browseRow{label: sessionLabel(version.ref), version: &version})
		}
	} else {
		for _, entry := range p.tree.dirs[p.dir] {
			if p.tree.combined && p.dir == "" && entry.directory == "drive" {
				for _, drive := range p.tree.dirs["drive"] {
					drive.label = browseAbsolutePath(drive.directory)
					p.rows = append(p.rows, drive)
				}
				continue
			}
			if p.tree.combined && p.dir == "" && entry.directory != "" {
				entry.label = browseAbsolutePath(entry.directory)
			}
			p.rows = append(p.rows, entry)
		}
		slices.SortFunc(p.rows, func(a, b browseRow) int {
			if (a.directory != "") != (b.directory != "") {
				if a.directory != "" {
					return -1
				}
				return 1
			}
			return strings.Compare(a.label, b.label)
		})
	}
	p.selected = min(p.selected, max(0, len(p.rows)-1))
	if selected.file != "" || selected.directory != "" {
		for i, row := range p.rows {
			if row.file == selected.file && row.directory == selected.directory {
				p.selected = i
				break
			}
		}
	}
}

func browseAbsolutePath(name string) string {
	switch {
	case name == "root":
		return "/"
	case strings.HasPrefix(name, "root/"):
		return strings.TrimPrefix(name, "root")
	case name == "unc" || strings.HasPrefix(name, "unc/"):
		return `\\` + strings.ReplaceAll(strings.TrimPrefix(name, "unc/"), "/", `\`)
	case strings.HasPrefix(name, "drive/"):
		volume, relative, _ := strings.Cut(strings.TrimPrefix(name, "drive/"), "/")
		return volume + `:\` + strings.ReplaceAll(relative, "/", `\`)
	default:
		return name
	}
}

func (p *browsePage) selectedVersion() *browseVersion {
	if p.details != nil {
		return p.details
	}
	if len(p.rows) == 0 {
		return nil
	}
	return p.rowVersion(p.rows[p.selected])
}

func (p *browsePage) rowVersion(row browseRow) *browseVersion {
	if p.comparison != nil && p.change == nil && row.file != "" {
		change := p.comparison.changes[row.file]
		if change.after != nil {
			return change.after
		}
		return change.before
	}
	if row.file != "" && p.tree != nil && !p.tree.combined {
		versions := p.tree.versions[row.file]
		if len(versions) == 1 {
			return &versions[0]
		}
	}
	return row.version
}
