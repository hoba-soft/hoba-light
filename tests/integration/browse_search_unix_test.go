//go:build !windows

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowseFilenameSearch(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required for PTY test")
	}
	c := newCLI(t)
	report := filepath.Join(c.source, "docs", "Отчёт.txt")
	writeFile(t, report, []byte("original saved report\n"))
	writeFile(t, filepath.Join(c.source, "other", "Отчёт.txt"), []byte("other report\n"))
	c.ok("backup", c.source, "--comment", "initial-token")
	old := latestRef(c.refs()).Session
	c.ok("backup", c.source, "--comment", "duplicate-token")
	duplicate := latestRef(c.refs()).Session
	writeFile(t, report, []byte("changed saved report\n"))
	c.ok("backup", c.source, "--comment", "changed-token")
	newer := latestRef(c.refs()).Session
	config := filepath.Join(c.root, "browse.yaml")
	yamlFile(t, config, Config{Storage: c.storage})
	script := filepath.Join(c.root, "search.expect")
	writeFile(t, script, []byte(`
set timeout 8
encoding system utf-8
set old [lindex $argv end-2]
set duplicate [lindex $argv end-1]
set newer [lindex $argv end]
spawn sh -c {stty rows 24 cols 60; exec "$@"} sh {*}[lrange $argv 0 end-3]
proc check {text} {
 global spawn_id snapshot
 expect {
  -exact $text {set snapshot $expect_out(buffer);return}
  timeout {puts stderr "Timed out: $text";exit 1}
  eof {puts stderr "Exited: $text";exit 1}
 }
}
check "f Find files"
# The current list filter must not hide an earlier occurrence from search.
send "/duplicate-token\r"
check "Filter: duplicate-token"
check "f Find files"
send "fignored"
check "Find name: ignored"
send "\033"
check "f Find files"
send "/duplicate-token\r"
check "Filter: duplicate-token"
check "f Find files"
send "fОТЧЁТ\r"
check "Find files: ОТЧЁТ"
check "f Find files"
foreach address [list "$old/docs/Отчёт.txt" "$old/other/Отчёт.txt" "$newer/docs/Отчёт.txt"] {
 if {[string first $address $snapshot]<0} {puts stderr "Missing result: $address\n$snapshot";exit 1}
}
if {[string first "$duplicate/" $snapshot]>=0} {puts stderr "Duplicate backup shown";exit 1}
if {[regexp -all {[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}} $snapshot]!=3} {
 puts stderr "Expected one date per unique file version: $snapshot";exit 1
}
send "/docs initial-token\r"
check "Filter: docs initial-token"
check "$old/docs/Отчёт.txt"
check "Esc Reset"
send "\r"
check "Отчёт.txt — text"
check "original saved report"
check "r Restore"
send "r"
check "Restored "
send "h"
check "Filter: docs initial-token"
check "Esc Reset"
send "\033"
check "f Find files"
# A second search replaces the results and a no-match search remains usable.
send "fmissing-name\r"
check "Find files: missing-name"
check "No matches."
check "f Find files"
send "fотчёт\r"
check "Find files: отчёт"
check "f Find files"
send "/changed-token\r"
check "Filter: changed-token"
check "$newer/docs/Отчёт.txt"
check "Esc Reset"
send "r"
check "Restored "
send "\033"
check "f Find files"
send "\033"
check "Filter: duplicate-token"
check "d Compare / clear base"
check "f Find files"
# Search remains global from the progressively loaded file tree too.
send "\t"
check "File tree"
check "f Find files"
send "fотчёт\r"
check "Find files: отчёт"
check "f Find files"
send "\r"
check "changed saved report"
check "r Restore"
send "h"
check "Find files: отчёт"
send "h"
check "File tree"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", config, "browse", old[:8], duplicate[:8], newer[:8])
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("filename search: %v\n%s", err, output)
	}
	assertTree(t, filepath.Join(c.root, "hobalight_restore", old[:8]), map[string][]byte{"docs/Отчёт.txt": []byte("original saved report\n")})
	assertTree(t, filepath.Join(c.root, "hobalight_restore", newer[:8]), map[string][]byte{"docs/Отчёт.txt": []byte("changed saved report\n")})
}
