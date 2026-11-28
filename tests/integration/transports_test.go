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

func TestStandaloneStorageURL(t *testing.T) {
	requireLoopback(t)
	c := newCLI(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, storageBinary, "--storage", c.storage, "serve")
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
	env := map[string]string{"HOBALIGHT_STORAGE": strings.TrimSpace(url)}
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
