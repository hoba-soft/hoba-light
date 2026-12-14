package integration

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func requireLoopback(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if (errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)) && os.Getenv("CI") != "true" {
		t.Skipf("sandbox prohibits TCP listeners: %v", err)
	}
	must(t, err)
	must(t, l.Close())
}

func TestStandaloneStorageURL(t *testing.T) {
	requireLoopback(t)
	c := newCLI(t)
	url := startTestStorage(t, c.storage)
	env := c.serverConfig(strings.Replace(strings.TrimSpace(url), "http:", "HtTp:", 1))
	writeFile(t, filepath.Join(c.source, "file"), []byte("remote storage"))
	for _, binary := range []string{testBinary, standaloneAgentBinary} {
		c.binary = binary
		out, err := c.command(env, "backup", c.source)
		if err != nil {
			t.Fatalf("%s URL backup: %v\n%s", binary, err, out)
		}
	}
	client, err := objectapi.New(strings.TrimSpace(url))
	must(t, err)
	ids, err := client.Sessions()
	must(t, err)
	if len(ids) != 2 {
		t.Fatal(ids)
	}
	first, second := c.session(ids[0]), c.session(ids[1])
	if len(first.Files) != 1 || len(second.Files) != 1 || first.Files[0] != second.Files[0] {
		t.Fatalf("plugin transports produced different file identities: %v and %v", first.Files, second.Files)
	}
	for i, binary := range []string{testBinary, standaloneAgentBinary} {
		c.binary = binary
		destination := filepath.Join(c.root, filepath.Base(binary)+"-recovery")
		out, err := c.command(env, "restore-to", ids[i], ".", destination)
		if err != nil {
			t.Fatalf("%s URL restore: %v\n%s", binary, err, out)
		}
		if string(readFile(t, filepath.Join(destination, "file"))) != "remote storage" {
			t.Fatal("URL restore changed bytes")
		}
	}
}

func TestKnownFileRestoreDoesNotRequireSessionInventory(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "file"), []byte("recoverable bytes"))
	c.ok("backup", c.source)
	fileID := c.ids('F')[0]
	var brokenBucket string
	for i := 0; i < 256; i++ {
		bucket := filepath.Join(c.storage, "objects", fmt.Sprintf("%02x", i))
		if _, err := os.Stat(bucket); errors.Is(err, os.ErrNotExist) {
			brokenBucket = bucket
			break
		}
	}
	if brokenBucket == "" {
		t.Fatal("fixture has no unused object bucket")
	}
	writeFile(t, brokenBucket, []byte("unrelated damage"))

	check := func(t *testing.T, env map[string]string) {
		t.Helper()
		dest := filepath.Join(c.root, "recovered-"+filepath.Base(t.Name()))
		out, err := c.command(env, "restore-to", fileID, dest)
		if err != nil {
			t.Fatalf("known file restore failed: %v\n%s", err, out)
		}
		if got := string(readFile(t, filepath.Join(dest, "file"))); got != "recoverable bytes" {
			t.Fatalf("wrong bytes: %q", got)
		}
		out, err = c.command(env, "list")
		if err == nil || !strings.Contains(out, "object bucket is not a real directory") {
			t.Fatalf("inventory did not report broken bucket: %v\n%s", err, out)
		}
	}
	t.Run("local", func(t *testing.T) { check(t, nil) })
	t.Run("remote", func(t *testing.T) {
		requireLoopback(t)
		url := startTestStorage(t, c.storage)
		check(t, c.serverConfig(url))
	})
}

func startTestStorage(t *testing.T, path string) string {
	t.Helper()
	return startStorageBinary(t, storageBinary, path)
}

func TestCombinedServe(t *testing.T) {
	requireLoopback(t)
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "file"), []byte("served by combined binary"))
	url := startStorageBinary(t, testBinary, c.storage)
	out, err := c.command(c.serverConfig(url), "backup", c.source)
	if err != nil || len(c.ids('S')) != 1 {
		t.Fatalf("combined server: %v %s", err, out)
	}
}

func startStorageBinary(t *testing.T, binary, path string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, binary, "--config", filepath.Join(path, "hobalight.conf"), "serve")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	must(t, cmd.Start())
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	url, err := bufio.NewReader(stdout).ReadString('\n')
	must(t, err)
	return strings.TrimSpace(url)
}

func TestStorageEndpointSelectsTransport(t *testing.T) {
	c := newCLI(t)
	for _, binary := range []string{testBinary, standaloneAgentBinary} {
		c.binary = binary
		for endpoint, transport := range map[string]string{"": "pipe", "http://127.0.0.1:55000": "http", "https://example.test/backup": "http"} {
			out, err := c.command(c.serverConfig(endpoint), "info")
			must(t, err)
			requireOutput(t, out, "transport: "+transport)
		}
	}
	for _, binary := range []string{testBinary, storageBinary} {
		c.binary = binary
		out, err := c.command(c.serverConfig("https://example.test/backup"), "info")
		must(t, err)
		if binary == storageBinary {
			requireOutput(t, out, filepath.Base("client.conf"))
		}
	}
}

func (c *cliTest) serverConfig(url string) map[string]string {
	name := filepath.Join(c.root, "remote", "client.conf")
	yamlFile(c.t, name, Config{Server: url})
	return map[string]string{"HOBALIGHT_CONFIG": name}
}
