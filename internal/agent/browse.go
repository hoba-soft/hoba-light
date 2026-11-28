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

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

type browseRow struct {
	label, directory, file string
	session                *Reference
	version                *browseVersion
}

type browsePage struct {
	title    string
	dir      string
	file     string
	tree     *browseTree
	rows     []browseRow
	selected int
	details  *browseVersion
	view     string
	session  *Reference
	preview  *browseContent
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

func (p *browsePage) refresh() {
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
	refs, err := s.browseReferences(func(err error) {
		skipped++
		fmt.Fprintf(output, "Skipped %v\n", err)
	})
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
	sessions := &browsePage{title: "Session"}
	for _, ref := range refs {
		sessions.rows = append(sessions.rows, browseRow{label: browseSessionLabel(ref), session: &ref})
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
		inSession := pages[0] == sessions && len(pages) > 1
		headers := []string{displayPath(page.title, width)}
		if pages[0] == treeRoot && page.details == nil {
			location := browseAbsolutePath(page.dir)
			if page.file != "" {
				location = browseAbsolutePath(page.file)
			}
			headers = []string{"File tree"}
			if location != "" {
				headers[0] += "  " + displayPath(location, width-11)
			}
		}
		if inSession || page.details != nil {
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
			commands = append(commands, "r Restore")
		}
		commands = append(commands, "q Quit")
		if page.details != nil {
			commands = append(commands, "↑/↓ Scroll")
		} else {
			commands = append(commands, "↑/↓ Move", "Enter Open")
		}
		commands = append(commands, "← Back", "Tab Sessions/Tree")
		if page.view == "hex" {
			commands = append(commands, "t Text")
		} else if page.details != nil {
			commands = append(commands, "x Hex")
		}
		if canRestore {
			commands = append(commands, "o Restore & open")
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
			first = max(0, page.selected-limit+1)
		}
		for i := first; i < min(len(page.rows), first+limit); i++ {
			cursor := ""
			if page.preview == nil {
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
			case row.version != nil:
				hash = fmt.Sprintf("File %.8s", row.version.id)
				if inSession {
					label = ""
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
		}
		if len(page.rows) == 0 && (page.tree != combined || complete) {
			line("(empty)")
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
			if event.key == "t" && page.details == nil {
				event.key = "tree"
			}
			switch event.key {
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
			case "up", "down", "wheel-up", "wheel-down":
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
				if len(page.rows) != 0 {
					row := page.rows[page.selected]
					version := page.selectedVersion()
					switch {
					case row.session != nil:
						fmt.Fprint(output, "Loading session…\r\n")
						var files []browseFile
						var err error
						if inputErr := browseWithSignals(ctx, inFD, original, func() {
							files, err = s.browseFiles(*row.session)
						}); inputErr != nil {
							return inputErr
						}
						if err != nil {
							message = err.Error()
							break
						}
						tree := newBrowseTree()
						tree.add(files, false)
						pages = append(pages, &browsePage{tree: tree, session: row.session})
					case row.directory != "":
						pages = append(pages, &browsePage{title: row.directory, dir: row.directory, tree: page.tree})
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
		if err := term.Restore(fd, original); err != nil {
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
	case '\r', '\n', 'l':
		return "open", nil
	case 8, 127, 'h':
		return "back", nil
	case 'k':
		return "up", nil
	case 'j':
		return "down", nil
	case 27:
		if reader.Buffered() >= 2 {
			prefix, _ := reader.Peek(1)
			if prefix[0] == '[' || prefix[0] == 'O' {
				reader.Discard(1)
				code, _ := reader.ReadByte()
				switch code {
				case '<':
					return readBrowseMouse(reader)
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
		return "back", nil
	default:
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
