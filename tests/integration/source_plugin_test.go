package integration

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestFilesystemPluginBackupEndToEnd(t *testing.T) {
	for _, mode := range []string{"embedded", "process"} {
		t.Run(mode, func(t *testing.T) {
			c := newCLI(t)
			endpoint := c.storage
			if mode == "embedded" {
				// Install only the combined executable under its short name.
				c.binary = filepath.Join(t.TempDir(), "hl"+filepath.Ext(testBinary))
				writeExecutable(t, c.binary, testBinary)
			} else {
				requireLoopback(t)
				endpoint = servePluginTestStorage(t, c.storage)
				c.binary = standaloneAgentBinary
				withoutPlugin := filepath.Join(t.TempDir(), filepath.Base(standaloneAgentBinary))
				writeExecutable(t, withoutPlugin, standaloneAgentBinary)
				withPlugin := c.binary
				c.binary = withoutPlugin
				writeFile(t, filepath.Join(c.source, "probe"), []byte("probe"))
				out, err := c.command(map[string]string{"HOBALIGHT_STORAGE": endpoint}, "backup", c.source)
				if err == nil || !strings.Contains(out, "start filesystem plugin") {
					t.Fatalf("agent without its plugin: %v\n%s", err, out)
				}
				if len(c.ids('S')) != 0 {
					t.Fatal("failed plugin startup published a session")
				}
				must(t, os.Remove(filepath.Join(c.source, "probe")))
				c.binary = withPlugin
			}

			password := "integration-test-password"
			profile, err := objectcrypto.NewProfile(password)
			must(t, err)
			configName := filepath.Join(c.root, "plugin-test.conf")
			yamlFile(t, configName, Config{
				Storage: endpoint, Workers: 4, Encryption: &profile,
				Directories: []Source{{Path: c.source, Exclude: []string{"*.tmp"}}},
			})
			env := map[string]string{
				"HOBALIGHT_CONFIG": configName, "HOBALIGHT_STORAGE": endpoint, "HOBALIGHT_PASSWORD": password,
			}
			run := func(args ...string) string {
				t.Helper()
				out, err := c.command(env, args...)
				if err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out)
				}
				return out
			}

			tree := map[string][]byte{"empty": {}, "same-a": []byte("duplicate"), "nested/same-b": []byte("duplicate")}
			for i := range 8 {
				tree[fmt.Sprintf("nested/file-%02d", i)] = bytes.Repeat([]byte{byte(i), 0, 255, 10}, 50000)
			}
			for name, data := range tree {
				writeFile(t, filepath.Join(c.source, filepath.FromSlash(name)), data)
			}
			writeFile(t, filepath.Join(c.source, "nested", "excluded.tmp"), []byte("skip"))
			total := len(tree)
			if out := run("backup"); !strings.Contains(out, fmt.Sprintf("Progress: %d/%d (100%%)", total, total)) {
				t.Fatal(out)
			}
			filesBefore, blobsBefore := len(c.ids('F')), len(c.ids('B'))
			if filesBefore != total || blobsBefore >= filesBefore {
				t.Fatalf("expected one file object per input and deduplicated blobs, got %d files, %d blobs", filesBefore, blobsBefore)
			}
			for _, id := range c.ids('F') {
				if data := readFile(t, c.object(id)); !bytes.HasPrefix(data, []byte("HEF2")) {
					t.Fatal("file metadata was not encrypted")
				}
			}
			if out := run("backup"); !strings.Contains(out, fmt.Sprintf("Files: %d processed, 0 new, 0 errors", total)) {
				t.Fatal(out)
			}
			if len(c.ids('F')) != filesBefore || len(c.ids('B')) != blobsBefore {
				t.Fatal("repeat backup wrote new files or blobs")
			}

			previousSessions := make(map[string]bool)
			for _, id := range c.ids('S') {
				previousSessions[id] = true
			}
			tree["same-a"] = []byte("changed length and content")
			writeFile(t, filepath.Join(c.source, "same-a"), tree["same-a"])
			if out := run("backup"); !strings.Contains(out, fmt.Sprintf("Files: %d processed, 1 new, 0 errors", total)) {
				t.Fatal(out)
			}
			var session string
			for _, id := range c.ids('S') {
				if !previousSessions[id] {
					if session != "" {
						t.Fatal("backup published multiple new sessions")
					}
					session = id
				}
			}
			if session == "" {
				t.Fatal("backup did not publish a session")
			}
			if mode == "process" {
				// Restore with the copy that cannot start a filesystem plugin.
				isolated := filepath.Join(t.TempDir(), filepath.Base(c.binary))
				writeExecutable(t, isolated, c.binary)
				c.binary = isolated
			}
			destination := filepath.Join(c.root, "restored")
			run("restore-to", session, ".", destination)
			assertTree(t, destination, tree)

			// A single file is listed relative to its parent and restores by name.
			if mode == "process" {
				c.binary = standaloneAgentBinary
			}
			out := run("backup", filepath.Join(c.source, "same-a"))
			if !strings.Contains(out, "Files: 1 processed, 0 new, 0 errors") {
				t.Fatal(out)
			}
			// A broken symlink is a per-file error. A healthy sibling still saves.
			partial := filepath.Join(c.root, "partial")
			writeFile(t, filepath.Join(partial, "healthy"), []byte("healthy"))
			if err := os.Symlink(filepath.Join(partial, "absent"), filepath.Join(partial, "broken")); err != nil {
				t.Logf("symlink scenario skipped: %v", err)
				return
			}
			out, err = c.command(env, "backup", partial)
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 2 || !strings.Contains(out, "Files: 2 processed, 1 new, 1 errors") {
				t.Fatalf("expected a partial backup: %v\n%s", err, out)
			}
		})
	}
}

func writeExecutable(t *testing.T, destination, source string) {
	t.Helper()
	must(t, os.WriteFile(destination, readFile(t, source), 0755))
}

func servePluginTestStorage(t *testing.T, path string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	cmd := exec.CommandContext(ctx, storageBinary, "--storage", path, "serve")
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(variable), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Stderr = os.Stderr
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	url, err := bufio.NewReader(output).ReadString('\n')
	must(t, err)
	return strings.TrimSpace(url)
}
