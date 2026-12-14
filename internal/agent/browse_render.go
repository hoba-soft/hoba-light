package agent

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

func browseRightLabel(left, right string, width int) string {
	right = displayClip(right, width)
	if left == "" {
		return displayRight(right, width)
	}
	left = displayPath(left, width-runewidth.StringWidth(right)-2)
	if left == "" {
		return displayRight(right, width)
	}
	return left + displayRight(right, width-runewidth.StringWidth(left))
}

func browseFooter(commands []string, width int) []string {
	var lines []string
	line := ""
	for _, command := range commands {
		if line == "" {
			line = command
		} else if runewidth.StringWidth(line)+2+runewidth.StringWidth(command) <= width {
			line += "  " + command
		} else {
			lines = append(lines, line)
			line = command
		}
	}
	return append(lines, line)
}

func (b *browseUI) draw(scrolling bool) error {
	var frame strings.Builder
	const clearLine = "\x1b[K"
	page := b.current()
	page.refresh()
	showSourceTree := page.day && page.sourcesVisible(b.entry != nil && !b.finding)
	width, height := 100, 24
	if b.interactive {
		if wantMouse := page.preview != nil; wantMouse != b.mouseEnabled {
			if wantMouse {
				fmt.Fprint(&frame, "\x1b[?1000h\x1b[?1006h")
			} else {
				fmt.Fprint(&frame, "\x1b[?1000l\x1b[?1006l")
			}
			// A partial write may already have enabled mouse reporting.
			b.mouseEnabled = true
		}
		if w, h, err := term.GetSize(b.outFD); err == nil {
			width, height = w, h
		}
		frame.WriteString("\x1b[H")
		if !scrolling {
			frame.WriteString("\x1b[2J")
		}
	}
	framed := b.interactive && width >= 10 && height >= 8
	b.contentWidth = width
	if framed {
		b.contentWidth -= 4
	}
	line := func(value string) {
		value = displayClip(value, b.contentWidth)
		if framed {
			value = "│ " + value + strings.Repeat(" ", max(0, b.contentWidth-runewidth.StringWidth(value))) + " │"
		}
		if scrolling && !framed {
			frame.WriteString(clearLine)
		}
		frame.WriteString(value + "\r\n")
	}

	inSession := !b.inTree() && page.session != nil && page.comparison == nil && page.searchQuery == ""
	headers := b.headers(page, width, inSession)
	for _, header := range headers {
		if scrolling {
			frame.WriteString(clearLine)
		}
		fmt.Fprint(&frame, displayClip(header, width)+"\r\n")
	}
	if framed {
		fmt.Fprint(&frame, "┌"+strings.Repeat("─", width-2)+"┐\r\n")
	}

	footer := b.footer(page, width, showSourceTree)
	status := b.statusLines(page)
	extraRows := len(status)
	if b.message != "" {
		extraRows++
	}
	frameRows := 0
	if framed {
		frameRows = 2
	}
	limit := max(1, height-1-len(headers)-frameRows-len(footer)-extraRows)
	b.previewRows = limit

	b.drawRows(page, showSourceTree, inSession, line)
	for _, notice := range status {
		line(notice)
	}
	if framed {
		fmt.Fprint(&frame, "└"+strings.Repeat("─", width-2)+"┘\r\n")
	}
	for _, line := range footer {
		if scrolling {
			frame.WriteString(clearLine)
		}
		fmt.Fprint(&frame, displayClip(line, width)+"\r\n")
	}
	if b.message != "" {
		if scrolling {
			frame.WriteString(clearLine)
		}
		fmt.Fprint(&frame, displayPath(b.message, width)+"\r\n")
	}
	if scrolling {
		frame.WriteString("\x1b[J")
	}
	_, err := b.output.WriteString(frame.String())
	if err == nil {
		b.mouseEnabled = b.interactive && page.preview != nil
	}
	return err
}

func (b *browseUI) headers(page *browsePage, width int, inSession bool) []string {
	headers := []string{displayPath(page.title, width)}
	if b.inTree() && page.details == nil && page.searchQuery == "" {
		location := browseAbsolutePath(page.dir)
		if page.file != "" {
			location = browseAbsolutePath(page.file)
		}
		headers = []string{"File tree"}
		if location != "" {
			headers[0] += "  " + displayPath(location, width-11)
		}
	}
	if inSession || (page.details != nil && page.comparison == nil) {
		var ref *Reference
		fileHash := ""
		relative := page.dir
		if page.file != "" {
			relative = page.file + " — versions"
		}
		if page.details != nil {
			ref = &page.details.ref
			relative = page.details.path + " — " + page.view
			fileHash = fmt.Sprintf("File %.8s", page.details.id)
		} else {
			ref = page.session
		}
		date := "Session " + browseDatePath(*ref)
		breadcrumb := fmt.Sprintf("%.8s", ref.Session)
		if relative != "" {
			breadcrumb += "/" + relative
		}
		prefix := date + "  "
		available := width - runewidth.StringWidth(prefix)
		if fileHash != "" {
			available -= runewidth.StringWidth(fileHash) + 2
		}
		if runewidth.StringWidth(breadcrumb) <= available {
			headers = []string{prefix + breadcrumb}
		} else {
			headers = []string{date, breadcrumb}
		}
		if fileHash != "" {
			last := len(headers) - 1
			headers[last] = browseRightLabel(headers[last], fileHash, width)
		} else {
			last := len(headers) - 1
			headers[last] = displayPath(headers[last], width)
		}
	}
	if page.comparison != nil {
		headers = []string{fmt.Sprintf("Compare %.8s -> %.8s", page.comparison.before.Session, page.comparison.after.Session)}
		if page.comparison.roots != "" {
			headers = append(headers, displayPath(page.comparison.roots, width))
		}
		location := page.dir
		if page.change != nil {
			location = page.change.path + " — " + page.side + " (" + page.view + ")"
		}
		if location != "" {
			headers = append(headers, displayPath(location, width))
		}
	} else if page.searchQuery != "" {
		headers = []string{"Find files: " + page.searchQuery}
	}
	if b.compareBase != nil {
		headers = append(headers, displayPath(fmt.Sprintf("Base %s %.8s %s", b.compareBase.kind(), b.compareBase.ref.Session, b.compareBase.path), width))
	}
	if b.entry != nil {
		prompt := "Filter: "
		if b.finding {
			prompt = "Find name: "
		}
		headers = append(headers, prompt+b.entry.text+"▏")
	} else if page.filter != "" {
		headers = append(headers, "Filter: "+page.filter)
	}
	if b.interactive {
		headers = append([]string{b.programTitle}, headers...)
	}

	return headers
}

func (b *browseUI) footer(page *browsePage, width int, showSourceTree bool) []string {
	if b.entry != nil {
		return browseFooter([]string{"Enter Apply", "Esc Cancel", "Ctrl-U Clear"}, width)
	}
	canRestore := page.selectedVersion() != nil
	var commands []string
	if canRestore {
		label := "r Restore"
		if page.comparison != nil {
			side := page.side
			if page.change == nil {
				side = "after"
				if page.comparison.changes[page.rows[page.selected].file].after == nil {
					side = "before"
				}
			}
			label += " " + side
		}
		commands = append(commands, label)
	}
	commands = append(commands, "q Quit")
	if page.details != nil || page.change != nil {
		commands = append(commands, "↑/↓ Scroll")
	} else {
		commands = append(commands, "↑/↓ Move", "Enter Open")
	}
	commands = append(commands, "← Back", "Tab Sessions/Tree")
	if page.change != nil {
		commands = append(commands, "d Diff", "1 Before", "2 After", "t Text", "x Hex")
	} else if page.view == "hex" {
		commands = append(commands, "t Text")
	} else if page.details != nil {
		commands = append(commands, "x Hex")
	}
	if canRestore {
		commands = append(commands, "o Restore & open")
	}
	if len(page.rows) > 0 && page.target(page.rows[page.selected]) != nil {
		commands = append(commands, "d Compare / clear base")
	}
	if page.day {
		if page.filter == "" {
			if page.showSources {
				commands = append(commands, "s Hide sources")
			} else {
				commands = append(commands, "s Show sources")
			}
		}
		if showSourceTree && len(page.rows) > 0 && len(page.rows[page.selected].sourceLines) > 3 {
			commands = append(commands, "PgUp/PgDn Sources")
		}
	}
	if page.details == nil && page.change == nil {
		commands = append(commands, "/ Filter", "f Find files")
	}
	if page.filter != "" || b.compareBase != nil {
		commands = append(commands, "Esc Reset")
	}

	return browseFooter(commands, width)
}

func (b *browseUI) drawRows(page *browsePage, showSourceTree, inSession bool, line func(string)) {
	limit := b.previewRows
	first := 0
	if page.preview == nil {
		first = browseFirstRow(page.rows, page.selected, limit, showSourceTree)
		if showSourceTree && page.sourceOffset > 0 {
			first = page.selected
		}
	}
	usedRows := 0
	for i := first; i < len(page.rows) && usedRows < limit; i++ {
		row := page.rows[i]
		line(b.rowLabel(page, i, inSession))
		usedRows++
		if showSourceTree {
			offset := 0
			if i == page.selected {
				offset = page.sourceOffset
			}
			for _, source := range browseSourceWindow(row.sourceLines, offset, limit-usedRows) {
				line("  " + displayPath(source, b.contentWidth-2))
				usedRows++
			}
		}
	}
	if len(page.rows) == 0 && (page.tree != b.treeRoot.tree || b.complete) {
		if page.filter != "" || page.searchQuery != "" {
			line("No matches.")
		} else if page.comparison != nil {
			line("No file changes.")
		} else {
			line("(empty)")
		}
	}
}

func (b *browseUI) statusLines(page *browsePage) []string {
	var lines []string
	if page.tree == b.treeRoot.tree {
		if !b.complete {
			lines = append(lines, fmt.Sprintf("Loading file tree… %d/%d sessions", b.loaded, len(b.refs)))
		}
		if len(b.locked) > 0 {
			lines = append(lines, fmt.Sprintf("Locked sessions: %d. Unlock in calendar (Tab)", len(b.locked)))
		}
		if b.failed > 0 {
			lines = append(lines, fmt.Sprintf("Unable to load %d sessions", b.failed))
		}
	}
	if skipped := b.skipped + page.searchSkipped; skipped > 0 {
		lines = append(lines, fmt.Sprintf("Skipped sessions: %d. Check passwords or storage.", skipped))
	}
	return lines
}

func (b *browseUI) rowLabel(page *browsePage, i int, inSession bool) string {
	cursor := ""
	if page.preview == nil && page.change == nil {
		cursor = "  "
		if i == page.selected {
			cursor = "> "
		}
	}
	row := page.rows[i]
	label := row.label
	hash := ""
	switch {
	case row.session != nil:
		hash = fmt.Sprintf("Session %.8s", row.session.Session)
	case row.version != nil && page.searchQuery != "":
		label = browseSearchRow(*row.version, b.contentWidth-runewidth.StringWidth(cursor))
	case row.version != nil:
		hash = fmt.Sprintf("File %.8s", row.version.id)
		if inSession {
			if row.file == "" {
				label = ""
			}
		} else {
			hash = fmt.Sprintf("Session %.8s  %s", row.version.ref.Session, hash)
		}
	case row.file != "" && inSession:
		if versions := page.tree.versions[row.file]; len(versions) == 1 {
			hash = fmt.Sprintf("File %.8s", versions[0].id)
		}
	}
	if b.compareBase != nil && b.compareBase.matches(page.target(row)) {
		label = "[base] " + label
	}
	if hash != "" {
		available := b.contentWidth - runewidth.StringWidth(cursor)
		if row.session != nil {
			label = displayClip(label, max(0, available-runewidth.StringWidth(hash)-2))
		}
		label = browseRightLabel(label, hash, available)
	}

	return cursor + label
}
