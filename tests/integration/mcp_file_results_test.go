package integration

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPFileResultsOverStdio(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "a.txt"), []byte("saved contents"))
	writeFile(t, filepath.Join(c.source, "b.txt"), []byte("recoverable"))
	c.ok("backup", c.source)
	sessionID := latestRef(c.refs()).Session

	config := filepath.Join(c.root, "mcp-files.conf")
	yamlFile(t, config, Config{Storage: c.storage, Transport: "pipe"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, testBinary, "--config", config, "mcp")
	cmd.Dir = c.root
	for _, value := range cmd.Environ() {
		if !strings.HasPrefix(strings.ToUpper(value), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	cmd.Env = append(cmd.Env, "HOBALIGHT_STORAGE_BINARY="+storageBinary)
	client := mcp.NewClient(&mcp.Implementation{Name: "hoba-file-results-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	must(t, err)
	defer session.Close()

	rangeResult := callMCP[struct {
		Offset     int64
		NextOffset int64 `json:"next_offset"`
		Data       string
	}](t, ctx, session, "read_file", map[string]any{
		"session_id": sessionID, "path": "a.txt", "offset": 2, "max_bytes": 3,
	})
	if rangeResult.Offset != 2 || rangeResult.NextOffset != 5 || rangeResult.Data != "ved" {
		t.Fatalf("unexpected range result: %+v", rangeResult)
	}

	destination := filepath.Join(c.root, "partial")
	writeFile(t, filepath.Join(destination, "a.txt"), []byte("existing contents"))
	out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "restore", Arguments: map[string]any{
		"id": sessionID, "destination": destination,
	}})
	must(t, err)
	var report struct {
		Status          string
		Destination     string
		Restored        int
		Failed          int
		ErrorsTruncated bool `json:"errors_truncated"`
		Error           string
		Failures        []struct{ Path, Error string }
	}
	wire, err := json.Marshal(out.StructuredContent)
	must(t, err)
	must(t, json.Unmarshal(wire, &report))
	if !out.IsError || report.Status != "completed_with_errors" || report.Restored != 1 || report.Failed != 1 ||
		report.ErrorsTruncated || len(report.Failures) != 1 || report.Failures[0].Path != "a.txt" ||
		report.Error == "" || report.Failures[0].Error == "" {
		t.Fatalf("partial restore should return a structured tool error: isError=%t report=%+v", out.IsError, report)
	}
	assertTree(t, destination, map[string][]byte{
		"a.txt": []byte("existing contents"),
		"b.txt": []byte("recoverable"),
	})
	must(t, session.Close())
}
