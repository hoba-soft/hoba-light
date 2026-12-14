package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

// The event loop is the only writer of browser state. Input and file tree
// workers send keys and batches to it without changing the displayed page.
type browseUI struct {
	agent   *Agent
	refs    []Reference
	skipped int

	output                    *os.File
	inFD, outFD               int
	interactive, mouseEnabled bool
	original                  *term.State
	programTitle              string
	contentWidth, previewRows int

	calendar, pages []*browsePage
	treeRoot        *browsePage
	updates         <-chan browseBatch
	loaded, failed  int
	complete        bool
	locked          []Reference
	retryLocked     bool

	compareBase *browseTarget
	message     string
	entry       *browseEntry
	finding     bool
}

func (b *browseUI) current() *browsePage { return b.pages[len(b.pages)-1] }
func (b *browseUI) inTree() bool         { return b.pages[0] == b.treeRoot }
func (p *browsePage) closePreview() {
	if p.preview != nil {
		p.preview.close()
	}
}

func (s *Agent) browse(ctx context.Context, input *os.File, output *os.File, start string) (result error) {
	if _, err := fmt.Fprintln(output, "Loading sessions…"); err != nil {
		return err
	}
	var statusErr error
	skipped := 0
	sourcePaths := map[string][]string{}
	refs, err := s.browseReferences(func(err error) {
		skipped++
		if statusErr == nil {
			_, statusErr = fmt.Fprintf(output, "Skipped %v\n", err)
		}
	}, func(ref Reference, session Session) { sourcePaths[ref.Session] = browseSourcePaths(session) })
	if statusErr != nil {
		return statusErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	inFD, outFD := int(input.Fd()), int(output.Fd())
	interactive := term.IsTerminal(inFD) && term.IsTerminal(outFD)
	var original *term.State
	recordCleanup := func(err error) {
		if err != nil {
			result = errors.Join(result, err)
		}
	}
	restoreDisplay := func(sequence string) {
		_, err := output.WriteString(sequence)
		recordCleanup(err)
	}
	if interactive {
		restoreOutput, err := enableBrowserOutput(output)
		if err != nil {
			return err
		}
		defer func() { recordCleanup(restoreOutput()) }()
		original, err = term.MakeRaw(inFD)
		if err != nil {
			return err
		}
		defer func() { recordCleanup(term.Restore(inFD, original)) }()
		defer restoreDisplay("\x1b[?25h\x1b[?1049l")
		if _, err := output.WriteString("\x1b[?1049h\x1b[?25l"); err != nil {
			return err
		}
	}
	calendar, err := browseCalendar(refs, sourcePaths, start)
	if err != nil {
		return err
	}

	if strings.Count(strings.TrimSuffix(start, "/"), "/") == 3 {
		day := calendar[len(calendar)-1]
		first, err := s.browseSessionPage(*day.baseRows[day.selected].session, "")
		if err != nil {
			return err
		}
		calendar = append(calendar, first)
	}

	combined := newBrowseTree(true)
	b := browseUI{
		agent:        s,
		refs:         refs,
		skipped:      skipped,
		output:       output,
		inFD:         inFD,
		outFD:        outFD,
		interactive:  interactive,
		original:     original,
		programTitle: s.clientName + " " + Version(),
		treeRoot:     &browsePage{title: "File tree", tree: combined},
		calendar:     calendar,
		pages:        calendar,
	}
	defer func() {
		if b.mouseEnabled {
			restoreDisplay("\x1b[?1000l\x1b[?1006l")
		}
		b.current().closePreview()
	}()
	return b.run(ctx, bufio.NewReader(input))
}

func (b *browseUI) run(parent context.Context, reader *bufio.Reader) error {
	ctx, cancel := context.WithCancel(parent)
	defer func() {
		cancel()
		// The active tree reader shares the agent's index until it closes updates.
		if b.updates != nil {
			for range b.updates {
			}
		}
	}()
	if err := b.draw(false); err != nil {
		return err
	}
	fd := -1
	if b.interactive {
		fd = b.inFD
	}
	keys, request := browseKeys(ctx, reader, fd)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case batch, ok := <-b.updates:
			b.treeBatch(ctx, batch, ok)
			dirty = b.current().tree == b.treeRoot.tree
		case <-ticker.C:
			if dirty {
				if err := b.draw(false); err != nil {
					return err
				}
				dirty = false
			}
		case event := <-keys:
			if errors.Is(event.err, io.EOF) {
				return nil
			}
			if event.err != nil {
				return event.err
			}
			if dirty {
				b.current().refresh()
			}
			b.message = ""
			effect, err := b.handleKey(ctx, event.key)
			if err != nil {
				return err
			}
			if effect == browseQuit {
				return nil
			}
			if err := b.draw(effect == browseScroll && b.interactive); err != nil {
				return err
			}
			dirty = false
			request <- struct{}{}
		}
	}
}
