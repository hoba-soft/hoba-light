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

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestBrowseNarrowTerminal(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect is required for a real pseudoterminal")
	}
	c := newCLI(t)
	data := []byte("contents restored from a narrow terminal")
	writeFile(t, filepath.Join(c.source, "example.txt"), data)
	c.ok("backup", c.source)
	plain := c.ids('S')[0]
	password := "terminal fixture password"
	profile, err := objectcrypto.NewProfile(password)
	must(t, err)
	encryptedConfig := filepath.Join(c.root, "encrypted.yaml")
	yamlFile(t, encryptedConfig, Config{Storage: c.storage, Encryption: &profile})
	writeFile(t, filepath.Join(c.source, "encrypted.txt"), []byte("requires a key"))
	out, err := c.command(map[string]string{"HOBALIGHT_PASSWORD": password}, "--config", encryptedConfig, "backup", c.source)
	if err != nil {
		t.Fatalf("encrypted backup: %v\n%s", err, out)
	}

	config := filepath.Join(c.root, "fresh", "agent.yaml")
	yamlFile(t, config, Config{Storage: c.storage})
	script := filepath.Join(c.root, "browse.expect")
	writeFile(t, script, []byte(`
set timeout 5
spawn sh -c {stty rows 24 cols 50; exec "$@"} sh {*}$argv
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
check "Skipped sessions: 1"
check "q Quit"
send "\r"
check "example.txt"
send "\r"
check "r Restore  q Quit"
send "r"
check "Restored "
send "q"
expect {
    eof { exit [lindex [wait] 3] }
    timeout { puts stderr "Quit did not close browse"; exit 1 }
}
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
	terminal, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("50-column browse: %v\n%s", err, terminal)
	}
	assertTree(t, filepath.Join(c.root, "hobalight_restore", plain[:8]), map[string][]byte{"example.txt": data})
}
