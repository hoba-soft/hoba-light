//go:build !windows

package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestBrowseNarrowTerminal(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect is required for a real pseudoterminal")
	}
	c := newCLI(t)
	data := []byte("contents restored from a narrow terminal\n" +
		strings.Repeat("streaming text fixture with a long line\n", 110) +
		"text beyond the initial preview\n")
	pdf := append([]byte("%PDF-1.7\n\x00\xff"), bytes.Repeat([]byte("stream fixture\n"), 400)...)
	writeFile(t, filepath.Join(c.source, "Car", "Polska", "example.txt"), data)
	writeFile(t, filepath.Join(c.source, "Car", "Polska", "sample.pdf"), pdf)
	c.ok("backup", c.source)
	plain := c.ids('S')[0]
	password := "terminal fixture password"
	profile, err := objectcrypto.NewProfile(password)
	must(t, err)
	encryptedConfig := filepath.Join(c.storage, "encrypted.yaml")
	yamlFile(t, encryptedConfig, Config{Encryption: &profile})
	writeFile(t, filepath.Join(c.source, "encrypted.txt"), []byte("requires a key"))
	out, err := c.command(map[string]string{"HOBALIGHT_PASSWORD": password}, "--config", encryptedConfig, "backup", c.source)
	if err != nil {
		t.Fatalf("encrypted backup: %v\n%s", err, out)
	}

	config := filepath.Join(c.storage, "agent.yaml")
	must(t, os.RemoveAll(c.cacheDir()))
	yamlFile(t, config, Config{})
	script := filepath.Join(c.root, "browse.expect")
	for _, opener := range []string{"open", "xdg-open"} {
		name := filepath.Join(c.root, opener)
		writeFile(t, name, []byte("#!/bin/sh\nprintf '%s\\n' \"$1\" >> opened-path\n"))
		must(t, os.Chmod(name, 0755))
	}
	writeFile(t, script, []byte(`
set timeout 5
set session [lindex $argv end]
set source [lindex $argv end-1]
spawn sh -c {stty rows 24 cols 50; exec "$@"} sh {*}[lrange $argv 0 end-2]
proc check {text} {
    global spawn_id
    expect {
        -exact $text { return }
        timeout { puts stderr "Timed out waiting for $text"; exit 1 }
        eof { puts stderr "Exited before showing $text"; exit 1 }
    }
}
check "(empty to skip)"
send "\r"
check "hobalight "
check "\r\nSessions  "
check "\r\n┌"
check "Skipped sessions: 1"
check "q Quit"
send "\r"
check "Car/"
send "\r"
check "$session/Car"
check "Polska/"
send "\r"
check "$session/Car/Polska"
check "example.txt"
check "r Restore  q Quit"
check "o Restore & open"
send "r"
check "o Restore & open"
check "Restored "
send "o"
check "o Restore & open"
check "Restored "
send "\033\[C"
check "example.txt — text"
check "┌"
check "contents restored from a narrow terminal"
check "r Restore  q Quit"
check "x Hex  o Restore & open"
send [string repeat j 125]
check "text beyond the initial preview"
send [string repeat k 130]
check "contents restored from a narrow terminal"
send "x"
check "example.txt — hex"
check "00000000  63 6f 6e 74"
check "|contents|"
check "t Text  o Restore & open"
send "t"
check "example.txt — text"
check "contents restored from a narrow terminal"
check "x Hex  o Restore & open"
send "h"
check "sample.pdf"
send "j\r"
check "sample.pdf — hex"
check "00000000  25 50 44 46"
check "|%PDF-1.7|"
check "00000008  0a 00 ff"
check "|...strea|"
send "\033\[B"
check "\033\[H\033\[Khobalight "
check "\r\n│ 00000008"
send "\033\[<65;1;1M"
check "\033\[H\033\[Khobalight "
check "\r\n│ 00000010"
send "\033\[<64;1;1M"
check "\033\[H\033\[Khobalight "
check "\r\n│ 00000008"
send "\033\[A"
check "\033\[H\033\[Khobalight "
check "\r\n│ 00000000"
send [string repeat j 550]
check "00001080"
send [string repeat k 560]
check "00000000  25 50 44 46"
send "\t"
check "File tree"
check "> /"
send "\r"
check "File tree  /"
foreach component [split [string trimleft $source "/"] "/"] {
    check "> $component/"
    send "\r"
}
check "> Car/"
send "\r"
check "> Polska/"
send "\r"
check "> example.txt"
send "j"
check "> sample.pdf"
send "ro\r"
check "Session $session  File "
check "o Restore & open"
if {[file exists "hobalight_restore/$session/Car/Polska/sample.pdf"]} {
    puts stderr "File tree restored a file before a version was selected"
    exit 1
}
send "r"
check "o Restore & open"
check "Restored "
send "o"
check "Restored "
send "\r"
check "sample.pdf — hex"
check "00000000  25 50 44 46"
send "q"
expect {
    eof { exit [lindex [wait] 3] }
    timeout { puts stderr "Quit did not close browse"; exit 1 }
}
`))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", config, "browse", c.source, plain[:8])
	cmd.Dir = c.root
	cmd.Env = append(cmd.Env, "PATH="+c.root+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") && !strings.HasPrefix(entry, "PATH=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	terminal, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("50-column browse: %v\n%s", err, terminal)
	}
	restoreDir := filepath.Join(c.root, "hobalight_restore", plain[:8])
	assertTree(t, restoreDir, map[string][]byte{
		"Car/Polska/example.txt": data,
		"Car/Polska/sample.pdf":  pdf,
	})
	opened, err := os.ReadFile(filepath.Join(c.root, "opened-path"))
	must(t, err)
	paths := strings.Split(strings.TrimSpace(string(opened)), "\n")
	names := []string{"example.txt", "sample.pdf"}
	if len(paths) != len(names) {
		t.Fatalf("unexpected opener calls: %q", paths)
	}
	for i, name := range names {
		want, err := filepath.EvalSymlinks(filepath.Join(restoreDir, "Car", "Polska", name))
		must(t, err)
		got, err := filepath.EvalSymlinks(paths[i])
		must(t, err)
		if got != want {
			t.Fatalf("system opener received %q, want %q", got, want)
		}
	}
}
