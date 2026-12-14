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

func TestBrowseSessionComparison(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required")
	}
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "changed.txt"), []byte("before change\n"))
	writeFile(t, filepath.Join(c.source, "removed.txt"), []byte("removed data\n"))
	c.ok("backup", c.source)
	old := c.ids('S')[0]
	writeFile(t, filepath.Join(c.source, "changed.txt"), []byte("after change\n"))
	must(t, os.Remove(filepath.Join(c.source, "removed.txt")))
	writeFile(t, filepath.Join(c.source, "added.txt"), []byte("added data\n"))
	c.ok("backup", c.source)
	newer := ""
	for _, id := range c.ids('S') {
		if id != old {
			newer = id
		}
	}
	script := filepath.Join(c.root, "compare.expect")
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
check "d Compare / clear base"
send "jd"
check {[base]}
check "d Compare / clear base"
send "\033"
check "d Compare / clear base"
send "dkd"
check "Compare "
check "+ added.txt"
check "~ changed.txt"
check "- removed.txt"
check "r Restore after"
send "r"
check "Restored "
send "j\r"
check "changed.txt — diff (auto)"
check "Content (text):"
check "d Diff"
send "1"
check "changed.txt — before (text)"
check "before change"
check "r Restore before"
send "r"
check "Restored "
send "2"
check "changed.txt — after (text)"
check "after change"
check "r Restore after"
send "r"
check "Restored "
send "dx"
check "changed.txt — diff (hex)"
check "Content (hex):"
send "t"
check "changed.txt — diff (text)"
check "Content (text):"
send "hj\r"
check "removed.txt — diff (auto)"
check "d Diff"
send "2"
check "(file absent after)"
send "1"
check "removed data"
check "r Restore before"
send "r"
check "Restored "
send "hh"
check "d Compare / clear base"
send "\r"
check "added.txt"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", filepath.Join(c.root, "config.yaml"), "browse")
	yamlFile(t, filepath.Join(c.root, "config.yaml"), Config{Storage: c.storage})
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("comparison terminal: %v\n%s", err, output)
	}
	assertTree(t, filepath.Join(c.root, "hobalight_restore", old[:8]), map[string][]byte{"changed.txt": []byte("before change\n"), "removed.txt": []byte("removed data\n")})
	assertTree(t, filepath.Join(c.root, "hobalight_restore", newer[:8]), map[string][]byte{"changed.txt": []byte("after change\n"), "added.txt": []byte("added data\n")})
}

func TestBrowseFileVersionComparison(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required")
	}
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "version.txt"), []byte("original version\n"))
	c.ok("backup", c.source, "--comment", "before-token")
	old := latestRef(c.refs()).Session
	writeFile(t, filepath.Join(c.source, "version.txt"), []byte("updated version\n"))
	c.ok("backup", c.source, "--comment", "after-token")
	newer := latestRef(c.refs()).Session
	config := filepath.Join(c.root, "browse.yaml")
	yamlFile(t, config, Config{Storage: c.storage})
	script := filepath.Join(c.root, "versions.expect")
	writeFile(t, script, []byte(`
set timeout 8
set source [lindex $argv end-2]
set old [lindex $argv end-1]
set newer [lindex $argv end]
spawn sh -c {stty rows 24 cols 60; exec "$@"} sh {*}[lrange $argv 0 end-3]
proc check {text} {
 global spawn_id
 expect {
  -exact $text {return}
  timeout {puts stderr "Timed out: $text";exit 1}
  eof {puts stderr "Exited: $text";exit 1}
 }
}
check "f Find files"
send "\t"
check "> /"
send "\r"
foreach component [split [string trimleft $source "/"] "/"] {
 check "> $component/"
 send "\r"
}
check "> version.txt"
send "\r"
check "after-token"
check "before-token"
check "d Compare / clear base"
send "jd"
check "Base file "
check {[base]}
check "d Compare / clear base"
send "\033"
check "d Compare / clear base"
send "d"
check "Base file "
check "d Compare / clear base"
# The base survives filtering the version list to the other version.
send "/after-token\r"
check "Filter: after-token"
check "Esc Reset"
send "d"
check "Compare $old -> $newer"
check "Content (text):"
check "d Diff"
send "x"
check "Content (hex):"
check "d Diff"
send "t"
check "Content (text):"
check "d Diff"
send "1"
check "original version"
check "r Restore before"
send "r"
check "Restored "
send "2"
check "updated version"
check "r Restore after"
send "r"
check "Restored "
send "h"
check "Filter: after-token"
check "Esc Reset"
send "\033"
check "d Compare / clear base"
send "djd"
check "Compare $newer -> $old"
check "Content (text):"
check "d Diff"
send "h"
check "d Compare / clear base"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", config, "browse", c.source, old[:8], newer[:8])
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("file version comparison: %v\n%s", err, output)
	}
	assertTree(t, filepath.Join(c.root, "hobalight_restore", old[:8]), map[string][]byte{"version.txt": []byte("original version\n")})
	assertTree(t, filepath.Join(c.root, "hobalight_restore", newer[:8]), map[string][]byte{"version.txt": []byte("updated version\n")})
}

func TestBrowseCompareArbitraryPaths(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect required")
	}
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "left", "item.txt"), []byte("original data\n"))
	writeFile(t, filepath.Join(c.source, "left", "other.txt"), []byte("another file\n"))
	c.ok("backup", c.source)
	writeFile(t, filepath.Join(c.source, "right", "item.txt"), []byte("changed data\n"))
	c.ok("backup", c.source)
	script := filepath.Join(c.root, "compare.expect")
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
check "d Compare / clear base"
send "j\rd"
check "Base directory"
check {[base] left/}
send "hk\rjd"
check "left/ -> right/"
check "~ item.txt"
check "- other.txt"
send "\r1"
check "original data"
send "2"
check "changed data"
send "hhkdjd"
check "left/ -> right/"
check "~ item.txt"
check "r Restore after"
send "hk\rd"
check "Base file"
send "jd"
check "left/item.txt -> left/other.txt"
check "Content (text):"
send "1"
check "original data"
check "r Restore before"
send "2"
check "another file"
check "r Restore after"
send "hdhhj\r"
check "Base file"
send "d"
check "Select another file"
send "\rd"
check "left/other.txt -> left/item.txt"
check "Content (text):"
send "q"
expect eof
exit [lindex [wait] 3]
`))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, expect, script, testBinary, "--config", filepath.Join(c.root, "config.yaml"), "browse")
	yamlFile(t, filepath.Join(c.root, "config.yaml"), Config{Storage: c.storage})
	cmd.Dir = c.root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("comparison terminal: %v\n%s", err, output)
	}
}
