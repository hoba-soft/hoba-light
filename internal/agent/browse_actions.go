package agent

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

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

type browseEffect int

const (
	browseRedraw browseEffect = iota
	browseScroll
	browseQuit
)

// Keep text entry ahead of shortcut translation. Navigation keys such as
// j, k and q must be literal characters in filters and searches.
func (b *browseUI) handleKey(ctx context.Context, key string) (browseEffect, error) {
	page := b.current()
	if key == "escape" {
		reset := resetBrowseState(b.pages)
		if reset || b.entry != nil || b.compareBase != nil {
			b.entry, b.compareBase, b.finding = nil, nil, false
			return browseRedraw, nil
		}
	}
	if b.entry != nil && key != "interrupt" {
		return browseRedraw, b.edit(ctx, key)
	}
	if (key == "/" || key == "f") && page.details == nil && page.change == nil {
		b.finding = key == "f"
		b.entry = &browseEntry{}
		if !b.finding {
			b.entry.text = page.filter
		}
		return browseRedraw, nil
	}
	key = browseNavigationKey(key)
	if key == "t" && page.details == nil && page.change == nil {
		key = "tree"
	}
	if page.change != nil && len(key) == 1 && strings.Contains("d12tx", key) {
		return browseRedraw, b.changeView(ctx, key)
	}
	switch key {
	case "q", "interrupt":
		return browseQuit, nil
	case "s":
		if page.day && page.filter == "" {
			page.showSources = !page.showSources
			page.sourceOffset = 0
		}
	case "d":
		return browseRedraw, b.compare(ctx)
	case "tree":
		b.switchTree(ctx)
	case "pageup", "pagedown":
		if page.day && page.sourcesVisible(false) && len(page.rows) > 0 {
			step := max(1, b.previewRows-3)
			if key == "pageup" {
				step = -step
			}
			page.sourceOffset = min(max(0, len(page.rows[page.selected].sourceLines)-1), max(0, page.sourceOffset+step))
		}
	case "up", "down", "wheel-up", "wheel-down":
		page.sourceOffset = 0
		step := 1
		if key == "up" || key == "wheel-up" {
			step = -1
		}
		if page.preview != nil {
			return browseScroll, b.work(ctx, func() error { return b.agent.scrollBrowsePreview(ctx, page, step, b.previewRows) })
		}
		page.selected = min(max(0, len(page.rows)-1), max(0, page.selected+step))
	case "back":
		if len(b.pages) > 1 {
			page.closePreview()
			b.pages = slices.Delete(b.pages, len(b.pages)-1, len(b.pages))
		}
	case "open":
		return browseRedraw, b.open(ctx)
	case "r", "o":
		return browseRedraw, b.restore(ctx, key == "o")
	case "x", "t":
		if page.details != nil {
			mode := "text"
			if key == "x" {
				mode = "hex"
			}
			return browseRedraw, b.preview(ctx, page.details, mode)
		}
	}
	return browseRedraw, nil
}

// Terminal errors stop the loop. Action errors leave the current page in
// place with a message, so a failed read or restore can be retried.
func (b *browseUI) work(ctx context.Context, action func() error) error {
	return browseWithSignals(ctx, b.inFD, b.original, func() {
		if err := action(); err != nil {
			b.message = err.Error()
		}
	})
}

func (b *browseUI) loadPage(ctx context.Context, replace bool, load func() (*browsePage, error)) error {
	return b.work(ctx, func() error {
		next, err := load()
		if err != nil {
			return err
		}
		if replace {
			b.current().closePreview()
			b.pages[len(b.pages)-1] = next
		} else {
			b.pages = append(b.pages, next)
		}
		return nil
	})
}

func (b *browseUI) edit(ctx context.Context, key string) error {
	page := b.current()
	apply, _ := b.entry.key(key)
	text := b.entry.text
	if apply {
		b.entry = nil
	}
	if !b.finding {
		page.filter = text
		page.selected = 0
		page.sourceOffset = 0
		return nil
	}
	if !apply || strings.TrimSpace(text) == "" {
		return nil
	}
	if _, err := b.output.WriteString("Searching files…\r\n"); err != nil {
		return err
	}
	return b.loadPage(ctx, page.searchQuery != "", func() (*browsePage, error) {
		return b.agent.browseSearch(ctx, b.refs, text)
	})
}

func (b *browseUI) changeView(ctx context.Context, key string) error {
	page := b.current()
	side, mode := page.side, page.view
	if mode != "text" && mode != "hex" {
		mode = ""
	}
	switch key {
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
	return b.loadPage(ctx, true, func() (*browsePage, error) {
		return b.agent.browseChangePreview(ctx, page.comparison, page.change, side, mode, b.previewRows, b.contentWidth)
	})
}

func (b *browseUI) compare(ctx context.Context) error {
	page := b.current()
	if len(page.rows) == 0 {
		return nil
	}
	target := page.target(page.rows[page.selected])
	if target == nil {
		return nil
	}
	if b.compareBase == nil {
		b.compareBase = target
		return nil
	}
	if b.compareBase.matches(target) {
		b.compareBase = nil
		return nil
	}
	return b.loadPage(ctx, false, func() (*browsePage, error) {
		next, err := b.agent.compareSelection(ctx, b.compareBase, target, b.previewRows, b.contentWidth)
		if err == nil {
			b.compareBase = nil
		}
		return next, err
	})
}

func (b *browseUI) switchTree(ctx context.Context) {
	b.current().closePreview()
	if b.inTree() {
		b.pages = b.calendar
		return
	}
	// Return to the deepest calendar level, including its cursor and filter.
	n := 1
	for n < len(b.pages) && b.pages[n].calendarLevel {
		n++
	}
	b.calendar = slices.Delete(b.pages, n, len(b.pages))
	b.pages = []*browsePage{b.treeRoot}
	if b.updates != nil {
		// A locked batch may still be waiting for the event loop after an unlock.
		b.retryLocked = true
	} else if b.complete {
		b.retryTree(ctx)
	} else {
		b.updates = b.agent.streamBrowseTree(ctx, b.refs)
	}
}

func (b *browseUI) open(ctx context.Context) error {
	page := b.current()
	if len(page.rows) == 0 || page.change != nil {
		return nil
	}
	row := page.rows[page.selected]
	switch {
	case page.comparison != nil:
		if row.directory != "" {
			b.pages = append(b.pages, &browsePage{comparison: page.comparison, dir: row.directory})
			return nil
		}
		return b.loadPage(ctx, false, func() (*browsePage, error) {
			return b.agent.browseChangePreview(ctx, page.comparison, page.comparison.changes[row.file], "diff", "", b.previewRows, b.contentWidth)
		})
	case row.calendar != nil:
		b.pages = append(b.pages, row.calendar)
	case row.session != nil:
		if _, err := b.output.WriteString("Loading session…\r\n"); err != nil {
			return err
		}
		return b.loadPage(ctx, false, func() (*browsePage, error) { return b.agent.browseSessionPage(*row.session, "") })
	case row.directory != "":
		if page.session != nil && page.tree == nil {
			return b.loadPage(ctx, false, func() (*browsePage, error) { return b.agent.browseSessionPage(*page.session, row.directory) })
		}
		b.pages = append(b.pages, &browsePage{title: row.directory, dir: row.directory, tree: page.tree, session: page.session})
	default:
		version := page.selectedVersion()
		if row.file != "" && version == nil {
			b.pages = append(b.pages, &browsePage{title: row.file + " — versions", file: row.file, tree: page.tree})
		}
		if page.details == nil && version != nil {
			return b.preview(ctx, version, "")
		}
	}
	return nil
}

func (b *browseUI) preview(ctx context.Context, v *browseVersion, mode string) error {
	return b.loadPage(ctx, b.current().preview != nil, func() (*browsePage, error) {
		return b.agent.browsePreview(ctx, v, mode, b.previewRows, b.contentWidth)
	})
}

func (b *browseUI) restore(ctx context.Context, open bool) error {
	v := b.current().selectedVersion()
	if v == nil {
		return nil
	}
	return b.work(ctx, func() error {
		result, err := b.agent.restoreWithContext(ctx, v.ref.Session, v.path, "", v.id, io.Discard)
		if err != nil {
			return err
		}
		if open {
			if err := openRestoredFile(ctx, result.target); err != nil {
				return fmt.Errorf("Restored %s. Could not open: %w", result.target, err)
			}
		}
		b.message = "Restored " + result.target
		return nil
	})
}
