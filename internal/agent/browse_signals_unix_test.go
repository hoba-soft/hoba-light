//go:build darwin || linux

package agent

import (
	"context"
	"fmt"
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
