package integration

import (
	"database/sql"
	"encoding/json"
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
	requireOutput(t, out, "Sessions: 1", "Active objects: 3,", "Trash: 1 files, 5 B", "Total stored:", "working_directory:", "executable:", "restore_default:", "trash_days: 30", strconv.Quote(c.storage))
	c.fails("usage: info", "info", "extra")
	// A broken config must not prevent help from being displayed.
	bad := filepath.Join(c.storage, "broken.conf")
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

	config := filepath.Join(root, "hobalight.conf")
	yamlFile(t, config, Config{})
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
	requireOutput(t, string(out), "hobalight-agent", "config: "+config, "storage: "+root, "transport: pipe")
	if _, err := os.Stat(filepath.Join(root, "objects")); !os.IsNotExist(err) {
		t.Fatalf("agent info opened storage: %v", err)
	}
}

func TestSharedClientState(t *testing.T) {
	c := newCLI(t)
	installed := filepath.Join(t.TempDir(), "hl"+filepath.Ext(testBinary))
	writeExecutable(t, installed, testBinary)
	config := filepath.Join(c.storage, "hobalight.conf")
	writeFile(t, config, []byte("storage: repository\ntrash_retention_days: 17\n"))

	writeFile(t, filepath.Join(c.source, "note"), []byte("hello"))
	run := func(binary string, args ...string) string {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"--config", config}, args...)...)
		for _, v := range os.Environ() {
			if !strings.HasPrefix(strings.ToUpper(v), "HOBALIGHT_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", cmd.Args, err, out)
		}
		return string(out)
	}
	for _, binary := range []string{installed, standaloneAgentBinary} {
		run(binary, "backup", c.source)
	}
	ids := c.ids('S')
	if len(ids) != 2 {
		t.Fatal(ids)
	}
	logs, err := filepath.Glob(filepath.Join(c.storage, "logs", "*.log"))
	must(t, err)
	if len(logs) != 2 {
		t.Fatal(logs)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		session := c.session(id)
		seen[session.Client] = true
		if session.Version == "" {
			t.Fatal("missing client version")
		}
		files, err := filepath.Glob(filepath.Join(c.storage, "sessions", "index.sqlite"))
		must(t, err)
		if len(files) != 1 {
			t.Fatal(files)
		}
		db, err := sql.Open("sqlite", files[0])
		must(t, err)
		var data []byte
		must(t, db.QueryRow("SELECT header FROM sessions WHERE hash=?", id).Scan(&data))
		must(t, db.Close())
		var ref Session
		must(t, json.Unmarshal(data, &ref))
		if ref.Client != session.Client || ref.Version != session.Version {
			t.Fatalf("incorrect cached client for %s", id)
		}
		found := false
		for _, log := range logs {
			data := string(readFile(t, log))
			if strings.HasSuffix(log, "_"+session.Client+"_backup.log") && strings.Contains(data, "session="+id) && strings.Contains(data, "client="+session.Client+" version="+session.Version) {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing client in log for %s", id)
		}
	}
	if !seen["hl"] || !seen["hobalight-agent"] {
		t.Fatal(seen)
	}
	for _, dir := range []string{"agent", "agent-logs"} {
		if _, err := os.Stat(filepath.Join(c.storage, dir)); !os.IsNotExist(err) {
			t.Fatal(dir, err)
		}
	}
	requireOutput(t, run(storageBinary, "info"), "trash_days: 17", "Sessions: 2")
	requireOutput(t, run(installed, "storage-info"), "trash_days: 17", "Sessions: 2")
	requireOutput(t, run(installed, "serve", "--help"), "Usage: hl ")
}
