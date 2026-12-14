package agent

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBrowseOutputFailure(t *testing.T) {
	output, err := os.CreateTemp(t.TempDir(), "output")
	must(t, err)
	must(t, output.Close())
	if err := (&Agent{}).browse(t.Context(), os.Stdin, output, ""); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("loading status: %v", err)
	}
	b := browseUI{output: output, treeRoot: &browsePage{tree: newBrowseTree(true)}, pages: []*browsePage{{}}}
	if err := b.run(t.Context(), bufio.NewReader(strings.NewReader("q"))); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("initial frame: %v", err)
	}
}

func TestBrowseTreeReentry(t *testing.T) {
	output, err := os.CreateTemp(t.TempDir(), "output")
	must(t, err)
	defer output.Close()
	tree := newBrowseTree(true)
	tree.add([]browseFile{{treePath: "root/a.txt"}, {treePath: "drive/C/b.txt"}})
	day := &browsePage{calendarLevel: true}
	root := &browsePage{tree: tree}
	b := browseUI{output: output, pages: []*browsePage{day}, treeRoot: root, complete: true}
	must(t, b.run(t.Context(), bufio.NewReader(strings.NewReader("\tj\n\t\tq"))))
	if b.current() != root || len(root.rows) != 2 || root.selected != 1 || root.rows[1].directory != "drive/C" {
		t.Fatalf("unexpected page after reentry: %+v", b.current())
	}
}

func TestBrowseCancelDuringRead(t *testing.T) {
	output, err := os.CreateTemp(t.TempDir(), "output")
	must(t, err)
	defer output.Close()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := browseUI{output: output, treeRoot: &browsePage{tree: newBrowseTree(true)}, pages: []*browsePage{{}}}
	done := make(chan error, 1)
	go func() { done <- b.run(ctx, bufio.NewReader(input)) }()
	// The pipe acknowledges the leading byte only once the reader takes it.
	// Leave the UTF-8 rune incomplete until the event loop returns.
	written := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte{0xc3})
		written <- err
	}()
	select {
	case err := <-written:
		must(t, err)
	case err := <-done:
		t.Fatalf("browser exited before reading input: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("browser did not start reading input")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation waited for blocked input")
	}
}
