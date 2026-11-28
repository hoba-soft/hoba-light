package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInfoStorageCLI(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "file"), []byte("data"))
	c.ok("backup", c.source)
	writeFile(t, filepath.Join(c.storage, "trash", "example"), []byte("trash"))
	out := c.ok("info")
	requireOutput(t, out, "Sessions: 1", "Active objects: 3,", "Trash: 1 files, 5 B", "Total stored:", "working_directory:", "executable:", "restore_default:", "trash_retention_days: 30", strconv.Quote(c.storage))
	c.fails("usage: info", "info", "extra")
	// A broken config must not prevent help from being displayed.
	bad := filepath.Join(c.root, "broken.conf")
	writeFile(t, bad, []byte("invalid: ["))
	requireOutput(t, c.ok("--config", bad), "Usage:")
	before, err := os.ReadDir(c.storage)
	must(t, err)
	c.ok("info")
	after, err := os.ReadDir(c.storage)
	must(t, err)
	if len(before) != len(after) {
		t.Fatal("info modified storage")
	}
}

func TestInfoAgentCLI(t *testing.T) {
	root := t.TempDir()
	storage := filepath.Join(root, "unopened-store")
	config := filepath.Join(root, "hobalight.conf")
	yamlFile(t, config, Config{Storage: storage, Transport: "pipe"})
	command := exec.Command(standaloneAgentBinary, "--config", config, "info")
	for _, entry := range command.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			command.Env = append(command.Env, entry)
		}
	}
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("agent info failed: %v\n%s", err, out)
	}
	requireOutput(t, string(out), "hobalight-agent", "config: "+config, "storage: "+storage, "transport: unavailable")
	backup := exec.Command(standaloneAgentBinary, "--config", config, "backup", root)
	backup.Env = command.Env
	out, err = backup.CombinedOutput()
	if err == nil {
		t.Fatal("standalone agent accepted local storage")
	}
	requireOutput(t, string(out), "requires an HTTP(S) storage URL")
	if _, err := os.Stat(storage); !os.IsNotExist(err) {
		t.Fatalf("agent info opened storage: %v", err)
	}
}
