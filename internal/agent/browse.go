package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

type browseRow struct {
	sourceLines            []string
	sources                []string
	label, directory, file string
	session                *Reference
	version                *browseVersion
}

type browsePage struct {
	compareVersion *browseVersion
	searchQuery    string
	showSources    bool
	sourceOffset   int
	baseRows       []browseRow
	filter         string
	comparison     *browseComparison
	change         *browseChange
	side           string
	title          string
	dir            string
	file           string
	tree           *browseTree
	rows           []browseRow
	selected       int
	details        *browseVersion
	view           string
	session        *Reference
	preview        *browseContent
}

type browseTree struct {
	dirs     map[string]map[string]browseRow
	versions map[string][]browseVersion
	seen     map[string]map[string]bool
	combined bool
}

func newBrowseTree() *browseTree {
	return &browseTree{
		dirs:     make(map[string]map[string]browseRow),
		versions: make(map[string][]browseVersion),
		seen:     make(map[string]map[string]bool),
	}
}

func (t *browseTree) add(files []browseFile, combined bool) {
	for _, f := range files {
		name := f.version.path
		if combined {
			name = f.treePath
		}
		if t.seen[name] == nil {
			t.seen[name] = make(map[string]bool)
		}
		if t.seen[name][f.version.id] {
			continue
		}
		t.seen[name][f.version.id] = true
		t.versions[name] = append(t.versions[name], f.version)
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
	label := sessionLabel(ref)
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
	row := p.rows[p.selected]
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

func openRestoredFile(ctx context.Context, target string) error {
	command := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "windows":
		process := exec.Command("explorer.exe", target)
		if err := process.Start(); err != nil {
			return err
		}
		go func() { _ = process.Wait() }()
		return nil
	}
	if output, err := exec.CommandContext(ctx, command, target).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w %s", command, err, strings.TrimSpace(string(output)))
	}
	return nil
}

type browseKey struct {
	key string
	err error
}

func (s *Agent) browse(parent context.Context, input *os.File, output *os.File) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fmt.Fprintln(output, "Loading sessions…")
	skipped := 0
	sourcePaths := map[string][]string{}
	refs, err := s.browseReferences(func(err error) {
		skipped++
		fmt.Fprintf(output, "Skipped %v\n", err)
	}, func(ref Reference, session Session) { sourcePaths[ref.Session] = browseSourcePaths(session) })
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	inFD, outFD := int(input.Fd()), int(output.Fd())
	interactive := term.IsTerminal(inFD) && term.IsTerminal(outFD)
	var original *term.State
	if interactive {
		restoreOutput, err := enableBrowserOutput(output)
		if err != nil {
			return err
		}
		defer restoreOutput()
		original, err = term.MakeRaw(inFD)
		if err != nil {
			return err
		}
		defer term.Restore(inFD, original)
		fmt.Fprint(output, "\x1b[?1049h\x1b[?25l")
		defer fmt.Fprint(output, "\x1b[?25h\x1b[?1049l")
	}
	var compareBase *Reference
	sessions := &browsePage{title: "Session", baseRows: []browseRow{}}
	for _, ref := range refs {
		sessions.baseRows = append(sessions.baseRows, browseRow{label: browseSessionLabel(ref), session: &ref, sources: sourcePaths[ref.Session], sourceLines: browseSourceTree(sourcePaths[ref.Session])})
	}

	reader := bufio.NewReader(input)
	keys := make(chan browseKey)
	request := make(chan struct{}, 1)
	request <- struct{}{}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-request:
			}
			key, err := readBrowseKey(reader)
			select {
			case keys <- browseKey{key, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	combined := newBrowseTree()
	combined.combined = true
	treeRoot := &browsePage{title: "File tree", tree: combined}
	pages := []*browsePage{sessions}
	var updates <-chan browseBatch
	loaded, failed := 0, 0
	started, complete, dirty := false, false, false
	message := ""
	var entry *browseEntry
	finding := false
	contentWidth, previewRows := 100, 16
	mouseEnabled := false
	programTitle := "hobalight " + Version()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	defer func() {
		if mouseEnabled {
			fmt.Fprint(output, "\x1b[?1000l\x1b[?1006l")
		}
		if preview := pages[len(pages)-1].preview; preview != nil {
			preview.close()
		}
	}()
	draw := func(scrolling bool) {
		var frame strings.Builder
		const clearLine = "\x1b[K"
		page := pages[len(pages)-1]
		page.refresh()
		showSourceTree := page == sessions && page.sourcesVisible(entry != nil && !finding)
		width, height := 100, 24
		if interactive {
			if wantMouse := page.preview != nil; wantMouse != mouseEnabled {
				if wantMouse {
					fmt.Fprint(&frame, "\x1b[?1000h\x1b[?1006h")
				} else {
					fmt.Fprint(&frame, "\x1b[?1000l\x1b[?1006l")
				}
				mouseEnabled = wantMouse
			}
			if w, h, err := term.GetSize(outFD); err == nil {
				width, height = w, h
			}
			frame.WriteString("\x1b[H")
			if !scrolling {
				frame.WriteString("\x1b[2J")
			}
		}
		framed := interactive && width >= 10 && height >= 8
		contentWidth = width
		if framed {
			contentWidth -= 4
		}
		line := func(value string) {
			value = displayClip(value, contentWidth)
			if framed {
				value = "│ " + value + strings.Repeat(" ", max(0, contentWidth-runewidth.StringWidth(value))) + " │"
			}
			if scrolling && !framed {
				frame.WriteString(clearLine)
			}
			frame.WriteString(value + "\r\n")
		}
		inSession := pages[0] == sessions && len(pages) > 1 && pages[1].session != nil && page.comparison == nil && page.searchQuery == ""
		headers := []string{displayPath(page.title, width)}
		if pages[0] == treeRoot && page.details == nil && page.searchQuery == "" {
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
				ref = pages[1].session
			}
			date := "Session " + sessionTime(*ref)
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
			location := page.dir
			if page.change != nil {
				location = page.change.path + " — " + page.side + " (" + page.view + ")"
			}
			if location != "" {
				headers = append(headers, displayPath(location, width))
			}
		} else if compareBase != nil {
			headers = append(headers, fmt.Sprintf("Base %.8s — select second session, d", compareBase.Session))
		}
		if page.compareVersion != nil {
			headers = append(headers, fmt.Sprintf("Base file %.8s — select second version, d", page.compareVersion.id))
		}
		if page.searchQuery != "" {
			headers = []string{"Find files: " + page.searchQuery}
		}
		if entry != nil {
			prompt := "Filter: "
			if finding {
				prompt = "Find name: "
			}
			headers = append(headers, prompt+entry.text+"▏")
		} else if page.filter != "" {
			headers = append(headers, "Filter: "+page.filter)
		}
		if interactive {
			headers = append([]string{programTitle}, headers...)
		}
		for _, header := range headers {
			if scrolling {
				frame.WriteString(clearLine)
			}
			fmt.Fprint(&frame, displayClip(header, width)+"\r\n")
		}
		if framed {
			fmt.Fprint(&frame, "┌"+strings.Repeat("─", width-2)+"┐\r\n")
		}
		canRestore := page.selectedVersion() != nil
		var commands []string
		if canRestore {
			label := "r Restore"
			if page.comparison != nil {
				side := "after"
				if page.selectedVersion().ref.Session == page.comparison.before.Session {
					side = "before"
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
		if page == sessions {
			commands = append(commands, "d Compare / clear base")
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
		if page.versionList() {
			commands = append(commands, "d Compare / clear base")
		}
		if page.details == nil && page.change == nil {
			commands = append(commands, "/ Filter", "f Find files")
		}
		if page.filter != "" || page.compareVersion != nil || compareBase != nil {
			commands = append(commands, "Esc Reset")
		}
		if entry != nil {
			commands = []string{"Enter Apply", "Esc Cancel", "Ctrl-U Clear"}
		}
		footer := browseFooter(commands, width)
		extraRows := 0
		if skipped > 0 {
			extraRows++
		}
		if message != "" {
			extraRows++
		}
		if page.tree == combined && !complete {
			extraRows++
		}
		if page.tree == combined && failed > 0 {
			extraRows++
		}
		frameRows := 0
		if framed {
			frameRows = 2
		}
		limit := max(1, height-1-len(headers)-frameRows-len(footer)-extraRows)
		previewRows = limit
		first := 0
		if page.preview == nil {
			first = browseFirstRow(page.rows, page.selected, limit, showSourceTree)
			if showSourceTree && page.sourceOffset > 0 {
				first = page.selected
			}
		}
		usedRows := 0
		for i := first; i < len(page.rows) && usedRows < limit; i++ {
			cursor := ""
			if page.preview == nil && page.change == nil {
				cursor = "  "
				if i == page.selected {
					cursor = "> "
				}
			}
			row := page.rows[i]
			label := row.label
			if row.session != nil && compareBase != nil && row.session.Session == compareBase.Session {
				label = "[base] " + label
			}
			if row.version != nil && page.compareVersion != nil && row.version.id == page.compareVersion.id {
				label = "[base] " + label
			}
			hash := ""
			switch {
			case row.session != nil:
				hash = fmt.Sprintf("Session %.8s", row.session.Session)
			case row.version != nil && page.searchQuery != "":
				label = browseSearchRow(*row.version, contentWidth-runewidth.StringWidth(cursor))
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
			if hash != "" {
				label = browseRightLabel(label, hash, contentWidth-runewidth.StringWidth(cursor))
			}
			line(cursor + label)
			usedRows++
			if showSourceTree {
				offset := 0
				if i == page.selected {
					offset = page.sourceOffset
				}
				for _, source := range browseSourceWindow(row.sourceLines, offset, limit-usedRows) {
					line("  " + displayPath(source, contentWidth-2))
					usedRows++
				}
			}
		}
		if len(page.rows) == 0 && (page.tree != combined || complete) {
			if page.filter != "" || page.searchQuery != "" {
				line("No matches.")
			} else if page.comparison != nil {
				line("No file changes.")
			} else {
				line("(empty)")
			}
		}
		if page.tree == combined {
			if !complete {
				line(fmt.Sprintf("Loading file tree… %d/%d sessions", loaded, len(refs)))
			}
			if failed > 0 {
				line(fmt.Sprintf("Unable to load %d sessions", failed))
			}
		}
		if skipped > 0 {
			line(fmt.Sprintf("Skipped sessions: %d. Check passwords or storage.", skipped))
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
		if message != "" {
			if scrolling {
				frame.WriteString(clearLine)
			}
			fmt.Fprint(&frame, displayPath(message, width)+"\r\n")
		}
		if scrolling {
			frame.WriteString("\x1b[J")
		}
		fmt.Fprint(output, frame.String())
		dirty = false
	}
	draw(false)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case batch, ok := <-updates:
			if !ok {
				updates, complete = nil, true
			} else {
				loaded++
				if batch.err != nil {
					failed++
				} else {
					combined.add(batch.files, true)
				}
			}
			dirty = pages[len(pages)-1].tree == combined
		case <-ticker.C:
			if dirty {
				draw(false)
			}
		case event := <-keys:
			if errors.Is(event.err, io.EOF) {
				return nil
			}
			if event.err != nil {
				return event.err
			}
			page := pages[len(pages)-1]
			page.refresh()
			scrolling := false
			message = ""
			if event.key == "escape" {
				reset := resetBrowseState(pages)
				if entry != nil || compareBase != nil {
					reset = true
				}
				entry, compareBase = nil, nil
				finding = false
				if reset {
					draw(false)
					request <- struct{}{}
					continue
				}
			}
			if entry != nil && event.key != "interrupt" {
				apply, _ := entry.key(event.key)
				if finding {
					if apply && strings.TrimSpace(entry.text) != "" {
						fmt.Fprint(output, "Searching files…\r\n")
						var result *browsePage
						var err error
						if inputErr := browseWithSignals(ctx, inFD, original, func() {
							result, err = s.browseSearch(ctx, refs, entry.text)
						}); inputErr != nil {
							return inputErr
						}
						if err != nil {
							message = err.Error()
						} else {
							if page.searchQuery != "" {
								pages[len(pages)-1] = result
							} else {
								pages = append(pages, result)
							}
						}
					}
				} else {
					page.filter = entry.text
					page.selected = 0
					page.sourceOffset = 0
				}
				if apply {
					entry = nil
					finding = false
				}
				draw(false)
				request <- struct{}{}
				continue
			}
			if (event.key == "/" || event.key == "f") && page.details == nil && page.change == nil {
				finding = event.key == "f"
				entry = &browseEntry{text: page.filter}
				if finding {
					entry.text = ""
				}
				draw(false)
				request <- struct{}{}
				continue
			}
			event.key = browseNavigationKey(event.key)
			if event.key == "t" && page.details == nil && page.change == nil {
				event.key = "tree"
			}
			if page.change != nil && strings.Contains("d12tx", event.key) && len(event.key) == 1 {
				side, mode := page.side, page.view
				if mode != "text" && mode != "hex" {
					mode = ""
				}
				switch event.key {
				case "d":
					side = "diff"
				case "1":
					side = "before"
				case "2":
					side = "after"
				case "t":
					mode = "text"
				case "x":
					mode = "hex"
				}
				var next *browsePage
				var err error
				if inputErr := browseWithSignals(ctx, inFD, original, func() {
					next, err = s.browseChangePreview(ctx, page.comparison, page.change, side, mode, previewRows, contentWidth)
				}); inputErr != nil {
					return inputErr
				}
				if err != nil {
					message = err.Error()
				} else {
					if page.preview != nil {
						page.preview.close()
					}
					pages[len(pages)-1] = next
				}
				draw(false)
				request <- struct{}{}
				continue
			}
			switch event.key {
			case "s":
				if page == sessions && page.filter == "" {
					page.showSources = !page.showSources
					page.sourceOffset = 0
				}
			case "d":
				if page.versionList() {
					v := page.selectedVersion()
					if v == nil {
						break
					}
					if page.compareVersion == nil {
						page.compareVersion = v
						break
					}
					if page.compareVersion.id == v.id {
						page.compareVersion = nil
						break
					}
					comparison := &browseComparison{before: page.compareVersion.ref, after: v.ref}
					change := &browseChange{path: browseAbsolutePath(page.file), mark: "~", before: page.compareVersion, after: v}
					var next *browsePage
					var err error
					if inputErr := browseWithSignals(ctx, inFD, original, func() {
						next, err = s.browseChangePreview(ctx, comparison, change, "diff", "", previewRows, contentWidth)
					}); inputErr != nil {
						return inputErr
					}
					if err != nil {
						message = err.Error()
					} else {
						page.compareVersion = nil
						pages = append(pages, next)
					}
					break
				}
				if page != sessions || len(page.rows) == 0 {
					break
				}
				ref := page.rows[page.selected].session
				if compareBase == nil {
					compareBase = ref
					break
				}
				if compareBase.Session == ref.Session {
					compareBase = nil
					break
				}
				fmt.Fprint(output, "Comparing sessions…\r\n")
				var comparison *browseComparison
				var err error
				if inputErr := browseWithSignals(ctx, inFD, original, func() {
					comparison, err = s.compareBrowseSessions(ctx, *compareBase, *ref)
				}); inputErr != nil {
					return inputErr
				}
				if err != nil {
					message = err.Error()
				} else {
					pages = append(pages, &browsePage{comparison: comparison})
					compareBase = nil
				}
			case "q", "interrupt":
				return nil
			case "tree":
				if page.preview != nil {
					page.preview.close()
				}
				if pages[0] == sessions {
					pages = []*browsePage{treeRoot}
					if !started {
						updates = s.streamBrowseTree(ctx, refs)
						started = true
					}
				} else {
					pages = []*browsePage{sessions}
				}
			case "pageup", "pagedown":
				if page == sessions && page.sourcesVisible(false) && len(page.rows) > 0 {
					step := max(1, previewRows-3)
					if event.key == "pageup" {
						step = -step
					}
					page.sourceOffset = min(max(0, len(page.rows[page.selected].sourceLines)-1), max(0, page.sourceOffset+step))
				}
			case "up", "down", "wheel-up", "wheel-down":
				page.sourceOffset = 0
				step := 1
				if event.key == "up" || event.key == "wheel-up" {
					step = -1
				}
				next := page.selected + step
				if page.preview != nil {
					scrolling = interactive
					var err error
					if inputErr := browseWithSignals(ctx, inFD, original, func() {
						err = s.scrollBrowsePreview(ctx, page, step, previewRows)
					}); inputErr != nil {
						return inputErr
					}
					if err != nil {
						message = err.Error()
					}
				} else {
					page.selected = min(max(0, len(page.rows)-1), max(0, next))
				}
			case "back":
				if len(pages) > 1 {
					if page.preview != nil {
						page.preview.close()
					}
					pages = pages[:len(pages)-1]
				}
			case "open":
				if page.comparison != nil {
					if page.change != nil || len(page.rows) == 0 {
						break
					}
					row := page.rows[page.selected]
					if row.directory != "" {
						pages = append(pages, &browsePage{comparison: page.comparison, dir: row.directory})
					} else {
						var next *browsePage
						var err error
						if inputErr := browseWithSignals(ctx, inFD, original, func() {
							next, err = s.browseChangePreview(ctx, page.comparison, page.comparison.changes[row.file], "diff", "", previewRows, contentWidth)
						}); inputErr != nil {
							return inputErr
						}
						if err != nil {
							message = err.Error()
						} else {
							pages = append(pages, next)
						}
					}
					break
				}
				if len(page.rows) != 0 {
					row := page.rows[page.selected]
					version := page.selectedVersion()
					switch {
					case row.session != nil:
						fmt.Fprint(output, "Loading session…\r\n")
						var next *browsePage
						var err error
						if inputErr := browseWithSignals(ctx, inFD, original, func() {
							next, err = s.browseSessionPage(*row.session, "")
						}); inputErr != nil {
							return inputErr
						}
						if err != nil {
							message = err.Error()
							break
						}
						pages = append(pages, next)
					case row.directory != "":
						if page.session != nil && page.tree == nil {
							var next *browsePage
							var err error
							if inputErr := browseWithSignals(ctx, inFD, original, func() { next, err = s.browseSessionPage(*page.session, row.directory) }); inputErr != nil {
								return inputErr
							}
							if err != nil {
								message = err.Error()
							} else {
								pages = append(pages, next)
							}
						} else {
							pages = append(pages, &browsePage{title: row.directory, dir: row.directory, tree: page.tree, session: page.session})
						}
					case row.file != "" && version == nil:
						pages = append(pages, &browsePage{title: row.file + " — versions", file: row.file, tree: page.tree})
					}
					if page.details == nil && version != nil {
						var preview *browsePage
						var err error
						if inputErr := browseWithSignals(ctx, inFD, original, func() {
							preview, err = s.browsePreview(ctx, version, "", previewRows, contentWidth)
						}); inputErr != nil {
							return inputErr
						}
						if err != nil {
							message = err.Error()
						} else {
							pages = append(pages, preview)
						}
					}
				}
			case "r", "o", "x", "t":
				if (event.key == "x" || event.key == "t") && page.details == nil {
					break
				}
				v := page.selectedVersion()
				if v != nil {
					var result restoreResult
					var preview *browsePage
					var err error
					if inputErr := browseWithSignals(ctx, inFD, original, func() {
						if event.key == "x" || event.key == "t" {
							view := "text"
							if event.key == "x" {
								view = "hex"
							}
							preview, err = s.browsePreview(ctx, v, view, previewRows, contentWidth)
							return
						}
						result, err = s.restoreWithContext(ctx, v.ref.Session, v.path, "", v.id, io.Discard)
						if err == nil && event.key == "o" {
							err = openRestoredFile(ctx, result.target)
							if err != nil {
								err = fmt.Errorf("Restored %s. Could not open: %w", result.target, err)
							}
						}
					}); inputErr != nil {
						return inputErr
					}
					if err != nil {
						message = err.Error()
					} else if preview != nil {
						if page.preview != nil {
							page.preview.close()
							pages[len(pages)-1] = preview
						} else {
							pages = append(pages, preview)
						}
					} else {
						message = "Restored " + result.target
					}
				}
			}
			draw(scrolling)
			request <- struct{}{}
		}
	}
}

// While synchronous work owns the UI, let the terminal deliver interrupts
// as signals because the keyboard reader is waiting for its next request.
func browseWithSignals(ctx context.Context, fd int, original *term.State, work func()) error {
	if original != nil {
		if err := browseSignalMode(fd, original); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	work()
	if err := ctx.Err(); err != nil {
		return err
	}
	if original != nil {
		_, err := term.MakeRaw(fd)
		return err
	}
	return nil
}

func readBrowseKey(reader *bufio.Reader) (string, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	switch b {
	case 3:
		return "interrupt", nil
	case '\t':
		return "tree", nil
	case '\r', '\n':
		return "open", nil
	case 8, 127:
		return "backspace", nil
	case 21:
		return "clear", nil
	case 27:
		if reader.Buffered() >= 2 {
			prefix, _ := reader.Peek(1)
			if prefix[0] == '[' || prefix[0] == 'O' {
				reader.Discard(1)
				code, _ := reader.ReadByte()
				switch code {
				case '<':
					return readBrowseMouse(reader)
				case '5', '6':
					end, err := reader.ReadByte()
					if err != nil {
						return "", err
					}
					if end != '~' {
						return "", nil
					}
					if code == '5' {
						return "pageup", nil
					}
					return "pagedown", nil
				case 'A':
					return "up", nil
				case 'B':
					return "down", nil
				case 'C':
					return "open", nil
				case 'D':
					return "back", nil
				}
				return "", nil
			}
		}
		return "escape", nil
	default:
		if b >= utf8.RuneSelf {
			if err := reader.UnreadByte(); err != nil {
				return "", err
			}
			r, _, err := reader.ReadRune()
			return string(r), err
		}
		return string(b), nil
	}
}

// SGR mouse reports contain the button code and cursor coordinates. Ignore
// click and release events so only the wheel acts on the preview.
func readBrowseMouse(reader *bufio.Reader) (string, error) {
	var report [32]byte
	for i := range report {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		if b == 'M' || b == 'm' {
			code, _, _ := strings.Cut(string(report[:i]), ";")
			if b == 'M' {
				switch code {
				case "64":
					return "wheel-up", nil
				case "65":
					return "wheel-down", nil
				}
			}
			return "", nil
		}
		report[i] = b
	}
	return "", nil
}
