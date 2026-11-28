//go:build !windows

package integration

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPShutdownCancelsActiveRestore(t *testing.T) {
	for _, notify := range []string{"signal", "stdin-eof"} {
		t.Run(notify, func(t *testing.T) {
			testMCPShutdownCancelsActiveRestore(t, notify)
		})
	}
}

func testMCPShutdownCancelsActiveRestore(t *testing.T, notify string) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "file"), []byte("data"))
	c.ok("backup", c.source)
	id := c.refs()[0].Session

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	owner, err := storage.Open(c.storage)
	must(t, err)
	repo, closeRepo := owner.API()
	defer closeRepo()
	handler := objectapi.Handler(repo)
	started, interrupted := make(chan struct{}, 1), make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/objects/") && strings.HasSuffix(r.URL.Path, "B") {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				select {
				case interrupted <- struct{}{}:
				default:
				}
			case <-ctx.Done():
			}
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	config := filepath.Join(c.root, "signal.conf")
	destination := filepath.Join(c.root, "restore")
	yamlFile(t, config, Config{Storage: server.URL})
	command := exec.CommandContext(ctx, standaloneAgentBinary, "--config", config, "mcp")
	command.Dir = c.root
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "HOBALIGHT_") {
			command.Env = append(command.Env, env)
		}
	}
	stdin, err := command.StdinPipe()
	must(t, err)
	stdout, err := command.StdoutPipe()
	must(t, err)
	must(t, command.Start())
	defer command.Process.Kill()
	processDone := make(chan error, 1)
	go func() { processDone <- command.Wait() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "shutdown-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: stdout, Writer: stdin}, nil)
	must(t, err)
	defer session.Close()
	finished := make(chan struct{})
	go func() {
		_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "restore", Arguments: map[string]any{"id": id, "destination": destination}})
		close(finished)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("restore did not start")
	}
	if notify == "signal" {
		must(t, command.Process.Signal(syscall.SIGTERM))
	} else {
		must(t, stdin.Close())
	}
	select {
	case <-interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not cancel the restore request")
	}
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("MCP still waiting for restore")
	}
	select {
	case err := <-processDone:
		must(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("MCP did not shut down")
	}
	entries, err := os.ReadDir(destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("restore left files after interruption: %v", entries)
	}
}

func TestMCPShutdownDoesNotWaitForBlockedStdout(t *testing.T) {
	for _, notify := range []string{"signal", "stdin-eof"} {
		t.Run(notify, func(t *testing.T) {
			testMCPShutdownDoesNotWaitForBlockedStdout(t, notify)
		})
	}
}

func testMCPShutdownDoesNotWaitForBlockedStdout(t *testing.T, notify string) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "file"), bytes.Repeat([]byte("data"), 1<<18))
	c.ok("backup", c.source)
	fileID := c.ids('F')[0]
	config := filepath.Join(c.root, "output.conf")
	yamlFile(t, config, Config{Storage: c.storage, Transport: "pipe"})

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, testBinary, "--config", config, "mcp")
	command.Dir = c.root
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "HOBALIGHT_") {
			command.Env = append(command.Env, env)
		}
	}
	stdin, err := command.StdinPipe()
	must(t, err)
	stdout, err := command.StdoutPipe()
	must(t, command.Start())
	defer command.Process.Kill()
	processDone := make(chan error, 1)
	go func() { processDone <- command.Wait() }()

	reader := bufio.NewReader(stdout)
	_, err = fmt.Fprintln(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"blocked-pipe","version":"1"}}}`)
	must(t, err)
	hello, err := reader.ReadString('\n')
	must(t, err)
	if !strings.Contains(hello, `"result"`) {
		t.Fatalf("MCP initialize failed: %s", hello)
	}
	_, err = fmt.Fprintln(stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	must(t, err)
	_, err = fmt.Fprintf(stdin, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_file","arguments":{"file_id":%q,"max_bytes":1048576}}}`+"\n", fileID)
	must(t, err)
	for {
		prefix, err := reader.Peek(40)
		must(t, err)
		if bytes.Contains(prefix, []byte(`"result"`)) {
			break
		}
		if !bytes.Contains(prefix, []byte(`"method"`)) {
			t.Fatalf("expected a notification or the start of the result, got %q", prefix)
		}
		_, err = reader.ReadString('\n')
		must(t, err)
	}
	// Keep stdout open but stop reading from the pipe.
	if notify == "signal" {
		must(t, command.Process.Signal(syscall.SIGTERM))
	} else {
		must(t, stdin.Close())
	}
	select {
	case err := <-processDone:
		must(t, err)
	case <-time.After(4 * time.Second):
		t.Fatal("MCP shutdown waited for the client to read its output")
	}
}
