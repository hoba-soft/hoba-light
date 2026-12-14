package agent

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Filters match all whitespace-separated terms without case sensitivity.
func browseMatches(text, query string) bool {
	text = strings.ToLower(text)
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func (p *browsePage) rowKey(row browseRow) string {
	if row.calendar != nil {
		return row.calendar.title
	}
	if row.session != nil {
		return "session:" + row.session.Session
	}
	if row.version != nil {
		// Combined version lists deduplicate by original path and file ID.
		// Unlocking a newer session can change both the session and relative path.
		if p.tree != nil && p.tree.combined && p.file != "" {
			return p.file + ":" + row.version.id
		}
		return row.version.ref.Session + ":" + row.version.path + ":" + row.version.id
	}
	return row.directory + ":" + row.file
}

func (p *browsePage) refresh() {
	selected := ""
	if p.selected < len(p.rows) {
		selected = p.rowKey(p.rows[p.selected])
	}
	p.refreshRows()
	if p.details != nil || p.change != nil {
		return
	}
	if p.filter != "" {
		rows := p.rows[:0]
		for _, row := range p.rows {
			text := row.label + " " + row.directory + " " + row.file
			if row.version != nil {
				text += " " + row.version.path + " " + row.version.ref.Directory + " " + row.version.ref.Comment
			}
			if row.session != nil {
				text += " " + sessionTime(*row.session) + " " + row.session.Session + " " + row.session.Comment
				var sources []string
				for _, source := range row.sources {
					if browseMatches(text+" "+source, p.filter) {
						sources = append(sources, source)
					}
				}
				if !browseMatches(text, p.filter) {
					if len(sources) == 0 {
						continue
					}
					row.sources = sources
					row.sourceLines = nil
				}
			} else if !browseMatches(text, p.filter) {
				continue
			}
			rows = append(rows, row)
		}
		p.rows = rows
	}
	for i := range p.rows {
		if p.rows[i].sourceLines == nil && len(p.rows[i].sources) > 0 {
			p.rows[i].sourceLines = browseSourceTree(p.rows[i].sources)
		}
	}
	p.selected = min(p.selected, max(0, len(p.rows)-1))
	if selected != "" && selected != ":" {
		for i, row := range p.rows {
			if p.rowKey(row) == selected {
				p.selected = i
				break
			}
		}
	}
}

func browseSourcePaths(session Session) []string {
	if len(session.Sources) > 0 {
		result := make([]string, 0, len(session.Sources))
		for _, source := range session.Sources {
			result = append(result, source.Path)
		}
		return result
	}
	if session.Source != "" {
		return []string{session.Source}
	}
	if session.Directory != "" {
		return []string{strings.TrimRight(session.Directory, "/") + "/"}
	}
	return nil
}

// Keep the selected session visible without treating its source children as
// selectable rows. The children do not change comparison keyboard navigation.
func browseFirstRow(rows []browseRow, selected, limit int, showSources bool) int {
	size := func(row browseRow) int {
		if showSources {
			return 1 + len(row.sourceLines)
		}
		return 1
	}
	if len(rows) == 0 {
		return 0
	}
	first := min(selected, len(rows)-1)
	used := min(limit, size(rows[first]))
	for first > 0 && used+size(rows[first-1]) <= limit {
		first--
		used += size(rows[first])
	}
	return first
}

type browseEntry struct{ text string }

func (e *browseEntry) key(key string) (apply, cancel bool) {
	switch key {
	case "open":
		return true, false
	case "escape":
		return false, true
	case "backspace":
		runes := []rune(e.text)
		if len(runes) > 0 {
			e.text = string(runes[:len(runes)-1])
		}
	case "clear":
		e.text = ""
	default:
		runes := []rune(key)
		if len(runes) == 1 && unicode.IsPrint(runes[0]) && len(e.text) < 1024 {
			e.text += key
		}
	}
	return false, false
}
func browseNavigationKey(key string) string {
	switch key {
	case "j":
		return "down"
	case "k":
		return "up"
	case "h", "backspace", "escape":
		return "back"
	case "l":
		return "open"
	}
	return key
}

// Source children occupy physical lines, but session selection remains stable.
func browseSourceWindow(sources []string, offset, limit int) []string {
	if limit <= 0 || len(sources) == 0 {
		return nil
	}
	offset = min(offset, len(sources)-1)
	var lines []string
	if offset > 0 && limit > 1 {
		lines = append(lines, fmt.Sprintf("… %d earlier lines (PgUp)", offset))
	}
	for i := offset; i < len(sources) && len(lines) < limit; i++ {
		if len(lines) == limit-1 && i < len(sources)-1 {
			lines = append(lines, fmt.Sprintf("└─ … %d more lines (PgDn)", len(sources)-i))
			break
		}
		lines = append(lines, sources[i])
	}
	return lines
}

func (p *browsePage) sourcesVisible(editing bool) bool {
	return p.showSources || p.filter != "" || editing
}

type browseSourceNode struct {
	name                string
	terminal, directory bool
	children            map[string]*browseSourceNode
}

// Compact unbranched prefixes, keeping explicitly configured parent sources
// visible even when another source is nested below them.
func browseSourceTree(sources []string) []string {
	root := &browseSourceNode{children: map[string]*browseSourceNode{}}
	for _, source := range sources {
		parts := strings.Split(strings.Trim(source, "/"), "/")
		if strings.HasPrefix(source, "//") {
			parts = append([]string{"//"}, parts...)
		} else if strings.HasPrefix(source, "/") {
			parts = append([]string{"/"}, parts...)
		}
		node := root
		for _, part := range parts {
			if part == "" {
				continue
			}
			if node.children[part] == nil {
				node.children[part] = &browseSourceNode{name: part, children: map[string]*browseSourceNode{}}
			}
			node = node.children[part]
		}
		node.terminal = true
		node.directory = strings.HasSuffix(source, "/")
	}
	var lines []string
	var walk func(*browseSourceNode, string)
	walk = func(parent *browseSourceNode, indent string) {
		names := make([]string, 0, len(parent.children))
		for name := range parent.children {
			names = append(names, name)
		}
		sort.Strings(names)
		for i, name := range names {
			node := parent.children[name]
			label := node.name
			for !node.terminal && len(node.children) == 1 {
				for _, child := range node.children {
					if !strings.HasSuffix(label, "/") {
						label += "/"
					}
					label += child.name
					node = child
				}
			}
			if (node.directory || len(node.children) > 0) && !strings.HasSuffix(label, "/") {
				label += "/"
			}
			branch, next := "├─ ", indent+"│  "
			if i == len(names)-1 {
				branch, next = "└─ ", indent+"   "
			}
			lines = append(lines, indent+branch+label)
			walk(node, next)
		}
	}
	walk(root, "")
	return lines
}

// Esc clears transient choices before it navigates back. Parent list filters remain intact.
func resetBrowseState(pages []*browsePage) bool {
	page := pages[len(pages)-1]
	reset := page.filter != "" || page.sourceOffset != 0
	page.filter = ""
	page.sourceOffset = 0
	return reset
}
