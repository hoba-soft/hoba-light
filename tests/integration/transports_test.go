package integration

import (
	"bufio"
	"bytes"
	"context"
	"errors"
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

func TestSeparateProcessTransports(t *testing.T) {
	for _, transport := range []string{"pipe", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			if transport == "tcp" {
				requireLoopback(t)
			}
			root := t.TempDir()
			config := filepath.Join(root, "config.yaml")
			yamlFile(t, config, map[string]any{"storage": filepath.Join(root, "store")})
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			c, stop, err := objectapi.Child(ctx, storageBinary, []string{"--config", config, "serve", "--parent", "--transport", transport}, transport, &stderr)
			must(t, err)
			defer stop()
			id := strings.Repeat("a", 64) + "S"
			// Intentionally not valid metadata: the transport must preserve opaque bytes.
			data := bytes.Repeat([]byte{0, 255, 1, 2, 3}, 1<<18)
			must(t, c.Create(id, bytes.NewReader(data)))
			for i := 0; i < 3; i++ {
				got, err := c.Read(id)
				must(t, err)
				if !bytes.Equal(got, data) {
					t.Fatal("payload changed")
				}
				if err = c.Create(id, strings.NewReader("replacement")); !errors.Is(err, os.ErrExist) {
					t.Fatalf("overwrite: %v", err)
				}
				ids, err := c.Sessions()
				must(t, err)
				if len(ids) != 1 || ids[0] != id {
					t.Fatal(ids)
				}
			}
			stop()
			stop()
			if _, err = c.Sessions(); err == nil {
				t.Fatal("closed child accepted a request")
			}
		})
	}
}

func TestBackupRestoreOverBothTransports(t *testing.T) {
	for _, transport := range []string{"pipe", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			if transport == "tcp" {
				requireLoopback(t)
			}
			c := newCLI(t)
			data := bytes.Repeat([]byte("contents for streamed restore\n"), 1<<17)
			writeFile(t, filepath.Join(c.source, "large"), data)
			env := map[string]string{"HOBALIGHT_TRANSPORT": transport}
			for i := 0; i < 2; i++ {
				out, err := c.command(env, "backup", c.source)
				if err != nil {
					t.Fatalf("backup: %v\n%s", err, out)
				}
			}
			refs := c.refs()
			dest := filepath.Join(c.root, "restored")
			out, err := c.command(env, "restore-to", refs[0].Session, ".", dest)
			if err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			if !bytes.Equal(readFile(t, filepath.Join(dest, "large")), data) {
				t.Fatal("restore changed bytes")
			}
			c.ok("verify")
		})
	}
}

// No --parent: stdin EOF must not stop an independently launched URL server.
func TestStandaloneStorageURL(t *testing.T) {
	requireLoopback(t)
	c := newCLI(t)
	config := filepath.Join(c.root, "server.yaml")
	yamlFile(t, config, map[string]any{"storage": c.storage})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, storageBinary, "--config", config, "serve", "--transport", "tcp")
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
	defer func() { cancel(); _ = cmd.Wait() }()
	url, err := bufio.NewReader(stdout).ReadString('\n')
	must(t, err)
	env := map[string]string{"HOBALIGHT_STORAGE": strings.TrimSpace(url), "HOBALIGHT_STORAGE_BINARY": filepath.Join(c.root, "must-not-launch")}
	writeFile(t, filepath.Join(c.source, "file"), []byte("remote storage"))
	out, err := c.command(env, "backup", c.source)
	if err != nil {
		t.Fatalf("URL backup: %v\n%s", err, out)
	}
	client, err := objectapi.New(strings.TrimSpace(url))
	must(t, err)
	ids, err := client.Sessions()
	must(t, err)
	if len(ids) != 1 {
		t.Fatal(ids)
	}
	destination := filepath.Join(c.root, "recovery")
	out, err = c.command(env, "restore-to", ids[0], ".", destination)
	if err != nil {
		t.Fatalf("URL restore: %v\n%s", err, out)
	}
	if string(readFile(t, filepath.Join(destination, "file"))) != "remote storage" {
		t.Fatal("URL restore changed bytes")
	}
}
