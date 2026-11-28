package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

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
}

type browseTree struct {
	dirs     map[string]map[string]browseRow
	versions map[string][]browseVersion
	seen     map[string]map[string]bool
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
			p.rows = append(p.rows, browseRow{label: sessionLabel(version.ref) + "  " + version.id[:8], version: &version})
		}
	} else {
		for _, entry := range p.tree.dirs[p.dir] {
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
	sessions := &browsePage{title: "Sessions"}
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
	treeRoot := &browsePage{title: "File tree", tree: combined}
	pages := []*browsePage{sessions}
	var updates <-chan browseBatch
	loaded, failed := 0, 0
	started, complete, dirty := false, false, false
	message := ""
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	draw := func() {
		page := pages[len(pages)-1]
		page.refresh()
		width, height := 100, 24
		if interactive {
			if w, h, err := term.GetSize(outFD); err == nil {
				width, height = w, h
			}
			fmt.Fprint(output, "\x1b[H\x1b[2J")
		}
		fmt.Fprint(output, displayClip(page.title, width)+"\r\n")
		help := "↑/↓ Move  Enter Open  ← Back  Tab Sessions/Tree"
		actions := "q Quit"
		if page.file != "" {
			actions = "r Restore  " + actions
		}
		footer := []string{actions + "  " + help}
		if displayClip(footer[0], width) != footer[0] {
			footer = []string{actions, help}
		}
		extraRows := 0
		if skipped > 0 {
			extraRows++
		}
		limit := max(1, height-4-len(footer)-extraRows)
		first := max(0, page.selected-limit+1)
		for i := first; i < min(len(page.rows), first+limit); i++ {
			cursor := "  "
			if i == page.selected {
				cursor = "> "
			}
			fmt.Fprint(output, cursor+displayClip(page.rows[i].label, max(1, width-2))+"\r\n")
		}
		if len(page.rows) == 0 && (page.tree != combined || complete) {
			fmt.Fprint(output, "(empty)\r\n")
		}
		if page.tree == combined {
			if !complete {
				fmt.Fprintf(output, "Loading file tree… %d/%d sessions\r\n", loaded, len(refs))
			}
			if failed > 0 {
				fmt.Fprintf(output, "Unable to load %d sessions\r\n", failed)
			}
		}
		if skipped > 0 {
			fmt.Fprint(output, displayClip(fmt.Sprintf("Skipped sessions: %d. Check passwords or storage.", skipped), width)+"\r\n")
		}
		if message != "" {
			fmt.Fprint(output, displayClip(displayText(message), width)+"\r\n")
		}
		for _, line := range footer {
			fmt.Fprint(output, displayClip(line, width)+"\r\n")
		}
		dirty = false
	}
	draw()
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
				draw()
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
			message = ""
			switch event.key {
			case "q", "interrupt":
				return nil
			case "tree":
				if pages[0] == sessions {
					pages = []*browsePage{treeRoot}
					if !started {
						updates = s.streamBrowseTree(ctx, refs)
						started = true
					}
				} else {
					pages = []*browsePage{sessions}
				}
			case "up":
				page.selected = max(0, page.selected-1)
			case "down":
				page.selected = min(max(0, len(page.rows)-1), page.selected+1)
			case "back":
				if len(pages) > 1 {
					pages = pages[:len(pages)-1]
				}
			case "open":
				if len(page.rows) != 0 {
					row := page.rows[page.selected]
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
						pages = append(pages, &browsePage{title: "Session " + row.label, tree: tree})
					case row.directory != "":
						pages = append(pages, &browsePage{title: row.directory, dir: row.directory, tree: page.tree})
					case row.file != "":
						pages = append(pages, &browsePage{title: row.file + " — versions", file: row.file, tree: page.tree})
					}
				}
			case "r":
				if len(page.rows) != 0 && page.rows[page.selected].version != nil {
					v := page.rows[page.selected].version
					var result restoreResult
					var err error
					if inputErr := browseWithSignals(ctx, inFD, original, func() {
						result, err = s.restoreWithContext(ctx, v.ref.Session, v.path, "", v.id, io.Discard)
					}); inputErr != nil {
						return inputErr
					}
					if err != nil {
						message = err.Error()
					} else {
						message = "Restored " + result.target
					}
				}
			}
			draw()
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
	case '\t', 't':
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
