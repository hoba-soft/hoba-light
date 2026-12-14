//go:build darwin || linux

package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/term"
)

func TestBrowseLoadingTerminalHelper(t *testing.T) {
	if os.Getenv("HOBALIGHT_TERMINAL_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	must(t, err)
	defer term.Restore(fd, state)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	err = browseWithSignals(ctx, fd, state, func() { fmt.Print("WAITING\r\n"); <-ctx.Done() })
	if err != context.Canceled {
		t.Fatalf("unexpected interrupt: %v", err)
	}
	fmt.Print("CANCELED\r\n")
}

func TestBrowseLoadingDoesNotEchoAndCanInterrupt(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required")
	}
	binary, err := os.Executable()
	must(t, err)
	script := filepath.Join(t.TempDir(), "loading.expect")
	must(t, os.WriteFile(script, []byte(`
set timeout 5
spawn {*}$argv
expect {
 -exact "WAITING" {}
 timeout {exit 1}
 eof {exit 1}
}
send "\033\[A"
after 150
send "\003"
expect {
 -exact "^\[" {puts stderr "Input was echoed";exit 1}
 -exact "CANCELED" {}
 timeout {exit 1}
 eof {exit 1}
}
expect eof
set result [wait]
exit [lindex $result 3]
`), 0600))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, binary, "-test.run=^TestBrowseLoadingTerminalHelper$")
	cmd.Env = append(os.Environ(), "HOBALIGHT_TERMINAL_HELPER=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("loading terminal: %v\n%s", err, output)
	}
}

func TestBrowseSplitEscape(t *testing.T) {
	input, writer, err := os.Pipe()
	must(t, err)
	defer input.Close()
	defer writer.Close()
	fd := int(input.Fd())
	for _, tc := range []struct{ prefix, tail, want string }{
		{"\x1b", "[A", "up"}, {"\x1bO", "B", "down"}, {"\x1b[", "C", "open"}, {"\x1b[6", "~", "pagedown"},
	} {
		// A pipe write returns only after the reader consumes the prefix.
		// Delay the rest so a buffered-only or zero-time poll cannot pass.
		prefix, send := io.Pipe()
		reader := bufio.NewReader(io.MultiReader(prefix, input))
		result := make(chan browseKey, 1)
		go func() {
			key, err := readBrowseKeyFD(reader, fd)
			result <- browseKey{key, err}
		}()
		_, err = io.WriteString(send, tc.prefix)
		must(t, err)
		must(t, send.Close())
		select {
		case early := <-result:
			t.Fatalf("returned before delayed suffix: %+v", early)
		case <-time.After(10 * time.Millisecond):
		}
		_, err = writer.WriteString(tc.tail)
		must(t, err)
		got := <-result
		must(t, got.err)
		if got.key != tc.want {
			t.Fatalf("%q + %q: %q", tc.prefix, tc.tail, got.key)
		}
	}
	reader := bufio.NewReader(input)
	for _, prefix := range []string{"\x1b", "\x1b[", "\x1bO"} {
		_, err = writer.WriteString(prefix)
		must(t, err)
		start := time.Now()
		key, err := readBrowseKeyFD(reader, fd)
		must(t, err)
		if elapsed := time.Since(start); key != "escape" || elapsed < 45*time.Millisecond || elapsed > time.Second {
			t.Fatalf("incomplete sequence %q: %q after %v", prefix, key, elapsed)
		}
		_, err = writer.WriteString("q")
		must(t, err)
		for _, want := range prefix[1:] + "q" {
			key, err := readBrowseKeyFD(reader, fd)
			must(t, err)
			if key != string(want) {
				t.Fatalf("got %q want %q", key, want)
			}
		}
	}
}
