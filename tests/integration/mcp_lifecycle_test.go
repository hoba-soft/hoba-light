package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPDisconnectCancelsBlockedBackup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started, canceled := make(chan struct{}), make(chan struct{})
	var first sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		active := false
		first.Do(func() { close(started); active = true })
		if !active {
			http.Error(w, "unexpected additional request", http.StatusInternalServerError)
			return
		}
		select {
		case <-request.Context().Done():
			close(canceled)
		case <-ctx.Done():
		}
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	config := filepath.Join(root, "mcp.conf")
	source := filepath.Join(root, "source")
	makeDir(t, source)
	yamlFile(t, config, Config{Storage: server.URL, Directories: []Source{{Path: source}}})
	command := exec.CommandContext(ctx, standaloneAgentBinary, "--config", config, "mcp")
	command.Dir = root
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "HOBALIGHT_") {
			command.Env = append(command.Env, env)
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "lifecycle-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command, TerminateDuration: 3 * time.Second}, nil)
	must(t, err)
	defer session.Close()
	run := callMCP[mcpRun](t, ctx, session, "backup", nil)
	if run.Status != "running" {
		t.Fatalf("backup did not start: %+v", run)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("backup did not reach storage")
	}

	must(t, session.Close())
	if command.ProcessState == nil || !command.ProcessState.Success() {
		t.Fatalf("MCP did not exit gracefully: %v", command.ProcessState)
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("storage request was never canceled")
	}
}
