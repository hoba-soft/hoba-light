//go:build !windows

package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowseFilterAndSourceTree(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required for terminal test")
	}
	c := newCLI(t)
	docs := filepath.Join(c.source, "docs")
	report := filepath.Join(docs, "Отчёт.txt")
	notes := filepath.Join(c.root, "notes.md")
	writeFile(t, report, []byte("old report contents\n"))
	c.ok("backup", c.source)
	old := latestRef(c.refs()).Session
	writeFile(t, report, []byte("new report contents\n"))
	writeFile(t, notes, []byte("standalone source\n"))
	config := filepath.Join(c.root, "combined.yaml")
	yamlFile(t, config, Config{Storage: c.storage, Directories: []Source{{Path: docs}, {Path: notes}}})
	c.ok("--config", config, "backup", "--comment", strings.Repeat("long comment ", 30)+"Заметка")

	// Browsing must display the saved inputs, not today's configuration.
	yamlFile(t, config, Config{Storage: c.storage, Directories: []Source{{Path: filepath.Join(c.root, "unrelated-config")}}})
	script := filepath.Join(c.root, "filter.expect")
	writeFile(t, script, []byte(`
set timeout 8
encoding system utf-8
spawn sh -c {stty rows 24 cols 60; exec "$@"} sh {*}$argv
proc check {text} {
 global spawn_id snapshot
 expect {
  -exact $text {set snapshot $expect_out(buffer); return}
  timeout {puts stderr "Timed out: $text";exit 1}
  eof {puts stderr "Exited: $text";exit 1}
 }
}
# Compact mode is the default; expanding does not change session selection.
check "s Show sources"
if {[string first "notes.md" $snapshot] >= 0} {puts stderr "Sources visible in compact mode"; exit 1}
# Match the full comment even though its suffix is clipped from the session row.
send "/ЗАМЕТКА\r"
check "Filter: ЗАМЕТКА"
check "notes.md"
check "source/docs"
check "Esc Reset"
send "\033"
check "s Show sources"
send "s"
check "notes.md"
check "source/docs"
check "s Hide sources"
check "/ Filter"
send "s"
check "s Show sources"
send "/notes.md\r"
check "Filter: notes.md"
check "notes.md"
check "Esc Reset"
# The forced tree must not change the preferred compact mode.
send "s"
check "notes.md"
check "Esc Reset"
send "\033"
check "s Show sources"
if {[string first "notes.md" $snapshot] >= 0} {puts stderr "Clearing filter did not restore compact mode"; exit 1}
check "/ Filter"
send "s"
check "notes.md"
check "s Hide sources"
check "/ Filter"
send "/no-such-source"
check "No matches."
send "\033"
check "notes.md"
check "/ Filter"
# Filter the session list by the saved source, then open that session.
send "/notes.md\r"
check "Esc Reset"
send "\033"
check "/ Filter"
# The older single-source session has a compact relative tree.
send "j\r"
check "docs/"
send "/docs\r"
check "Filter: docs"
send "\r"
check "Отчёт.txt"
send "/ОТЧЁТ\r"
check "Filter: ОТЧЁТ"
check "r Restore"
send "\r"
check "Отчёт.txt — text"
check "old report contents"
check "r Restore"
send "r"
check "Restored "
send "h"
check "Filter: ОТЧЁТ"
send "\033"
check "/ Filter"
send "h"
check "Filter: docs"
send "\033"
check "/ Filter"
send "h"
check "notes.md"
check "/ Filter"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", config, "browse")
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browse filter: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "unrelated-config") {
		t.Fatal("displayed current config instead of session sources")
	}
	assertTree(t, filepath.Join(c.root, "hobalight_restore", old[:8]), map[string][]byte{"docs/Отчёт.txt": []byte("old report contents\n")})
}

func TestBrowseLongSourceList(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required")
	}
	c := newCLI(t)
	var sources []Source
	for i := 0; i < 18; i++ {
		name := filepath.Join(c.source, fmt.Sprintf("source-%02d.txt", i))
		writeFile(t, name, []byte("source"))
		sources = append(sources, Source{Path: name})
	}
	config := filepath.Join(c.root, "sources.yaml")
	yamlFile(t, config, Config{Storage: c.storage, Directories: sources})
	c.ok("--config", config, "backup")
	script := filepath.Join(c.root, "sources.expect")
	writeFile(t, script, []byte(`
set timeout 8
spawn sh -c {stty rows 24 cols 60; exec "$@"} sh {*}$argv
proc check {text} {
 global spawn_id
 expect {
  -exact $text {return}
  timeout {puts stderr "Timed out: $text";exit 1}
  eof {puts stderr "Exited: $text";exit 1}
 }
}
check "s Show sources"
send "s"
check "source-00.txt"
check "more lines (PgDn)"
check "PgUp/PgDn Sources"
send "\033\[6~"
check "earlier lines (PgUp)"
check "source-17.txt"
check "PgUp/PgDn Sources"
send "\033\[5~"
check "source-00.txt"
check "PgUp/PgDn Sources"
send "/source-17\r"
check "Filter: source-17"
check "source-17.txt"
check "Esc Reset"
send "\033"
check "source-00.txt"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", config, "browse")
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("source paging: %v\n%s", err, output)
	}
}
