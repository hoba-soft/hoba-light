package agent

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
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

func TestBrowseQuitStopsTreeReader(t *testing.T) {
	agent := newStore(t, t.TempDir())
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	agent.client.Context = parent
	started, stopped := make(chan struct{}), make(chan struct{})
	agent.client.HTTP.Transport = backupProbeTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})
	output, err := os.CreateTemp(t.TempDir(), "output")
	must(t, err)
	defer output.Close()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	b := browseUI{
		agent: agent, output: output, refs: []Reference{{Session: strings.Repeat("a", 64) + "S"}},
		pages: []*browsePage{{calendarLevel: true}}, treeRoot: &browsePage{tree: newBrowseTree(true)},
	}
	done := make(chan error, 1)
	go func() { done <- b.run(parent, bufio.NewReader(input)) }()
	_, err = io.WriteString(writer, "\t")
	must(t, err)
	select {
	case <-started:
	case <-parent.Done():
		t.Fatal("tree request did not start")
	}
	_, err = io.WriteString(writer, "q")
	must(t, err)
	select {
	case err := <-done:
		must(t, err)
	case <-parent.Done():
		t.Fatal("quit did not cancel the tree request")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("browser returned with a tree request in flight")
	}
	if agent.client.Context != parent || parent.Err() != nil {
		t.Fatal("quit changed the foreground client context")
	}
}
