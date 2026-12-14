package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callMCP[T any](t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	var value T
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	must(t, err)
	if result.IsError {
		t.Fatalf("%s failed: %+v", name, result.Content)
	}
	data, err := json.Marshal(result.StructuredContent)
	must(t, err)
	must(t, json.Unmarshal(data, &value))
	return value
}

type mcpRun struct {
	RunID   string `json:"run_id"`
	Status  string
	Error   string
	Session struct {
		ID        string
		FileCount int `json:"file_count"`
		Sources   []struct{ Path, Status string }
	}
}

func waitMCPBackup(t *testing.T, ctx context.Context, session *mcp.ClientSession, arguments map[string]any) mcpRun {
	t.Helper()
	run := callMCP[mcpRun](t, ctx, session, "backup", arguments)
	if run.RunID == "" || run.Status != "running" {
		t.Fatalf("unexpected initial run: %+v", run)
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for run.Status == "running" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
			run = callMCP[mcpRun](t, ctx, session, "backup_status", map[string]any{"run_id": run.RunID})
		}
	}
	return run
}

func TestMCPAgentToolsOverStdio(t *testing.T) {
	c := newCLI(t)
	other := filepath.Join(c.root, "other")
	config := filepath.Join(c.root, "mcp.conf")
	yamlFile(t, config, Config{Storage: c.storage, Transport: "pipe", Directories: []Source{
		{Path: c.source, Exclude: []string{"*.tmp"}},
		{Path: other},
	}})
	file := filepath.Join(c.source, "notes.txt")
	writeFile(t, file, []byte("first version"))
	writeFile(t, filepath.Join(c.source, "exclude.tmp"), []byte("exclude"))
	writeFile(t, filepath.Join(other, "binary.dat"), []byte{0, 128, 255})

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
	progress := make(chan float64, 1)
	client := mcp.NewClient(&mcp.Implementation{Name: "hoba-integration", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
			if r.Params.ProgressToken == "sync" && r.Params.Progress > 0 {
				select {
				case progress <- r.Params.Progress:
				default:
				}
			}
		},
	})
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	must(t, err)
	defer session.Close()

	listed, err := session.ListTools(ctx, nil)
	must(t, err)
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	want := []string{"backup", "backup_status", "diff", "file_history", "find", "info", "list_files", "list_sessions", "read_file", "refresh", "restore"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools: got %v, want %v", names, want)
	}

	info := callMCP[struct{ Config, Transport string }](t, ctx, session, "info", nil)
	if info.Config != config || info.Transport != "pipe" {
		t.Fatalf("unexpected MCP configuration: %+v", info)
	}
	first := waitMCPBackup(t, ctx, session, map[string]any{"comment": "first MCP backup"})
	if first.Status != "completed" || first.Session.ID == "" || first.Session.FileCount != 2 || len(first.Session.Sources) != 2 {
		t.Fatalf("unexpected backup result: %+v", first)
	}

	writeFile(t, file, []byte("second revision contents"))
	params := &mcp.CallToolParams{Name: "backup", Arguments: map[string]any{"wait": true, "source": c.source, "comment": "second MCP backup"}}
	params.Meta = mcp.Meta{"progressToken": "sync"}
	result, err := session.CallTool(ctx, params)
	must(t, err)
	if result.IsError {
		t.Fatalf("sync backup: %v", result.Content)
	}
	var second mcpRun
	data, err := json.Marshal(result.StructuredContent)
	must(t, err)
	must(t, json.Unmarshal(data, &second))
	select {
	case <-progress:
	case <-ctx.Done():
		t.Fatal("missing synchronous progress notification")
	}
	polled := callMCP[mcpRun](t, ctx, session, "backup_status", map[string]any{"run_id": second.RunID})
	if polled.Session.ID != second.Session.ID {
		t.Fatal("synchronous result differs from saved status")
	}
	if second.Status != "completed" || second.Session.ID == first.Session.ID || second.Session.FileCount != 1 || len(second.Session.Sources) != 1 {
		t.Fatalf("unexpected selected-source result: %+v", second)
	}

	failed := callMCP[mcpRun](t, ctx, session, "backup", map[string]any{"wait": true, "timeout": 10, "source": filepath.Join(c.root, "missing")})
	if failed.Status != "failed" || failed.Error == "" || failed.Session.ID != "" {
		t.Fatalf("missing source should fail without creating a session: %+v", failed)
	}

	type listedFile struct {
		ID, Path string
	}
	sessions := callMCP[struct {
		Items      []struct{ ID string }
		Total      int
		NextOffset int `json:"next_offset"`
	}](t, ctx, session, "list_sessions", map[string]any{"limit": 1})
	if sessions.Total != 2 || len(sessions.Items) != 1 || sessions.Items[0].ID != second.Session.ID || sessions.NextOffset != 1 {
		t.Fatalf("unexpected session page: %+v", sessions)
	}
	secondPage := callMCP[struct{ Items []struct{ ID string } }](t, ctx, session, "list_sessions", map[string]any{"offset": sessions.NextOffset})
	if len(secondPage.Items) != 1 || secondPage.Items[0].ID != first.Session.ID {
		t.Fatalf("unexpected second session page: %+v", secondPage)
	}
	files := callMCP[struct {
		Files struct{ Items []listedFile }
	}](t, ctx, session, "list_files", map[string]any{"session_id": first.Session.ID})
	if len(files.Files.Items) != 2 {
		t.Fatalf("unexpected combined session files: %+v", files)
	}
	hits := callMCP[struct {
		Items []struct{ File listedFile }
	}](t, ctx, session, "find", map[string]any{"query": "notes", "session_id": first.Session.ID})
	if len(hits.Items) != 1 || hits.Items[0].File.Path != combinedFilePath(t, c.source, "notes.txt") {
		t.Fatalf("unexpected search: %+v", hits)
	}
	commentHits := callMCP[struct{ Total int }](t, ctx, session, "find", map[string]any{"query": "first MCP backup"})
	if commentHits.Total != 1 {
		t.Fatalf("session comments are not searchable: %+v", commentHits)
	}
	history := callMCP[struct {
		Versions struct{ Items []struct{ ID string } }
	}](t, ctx, session, "file_history", map[string]any{"session_id": first.Session.ID, "path": hits.Items[0].File.Path})
	if len(history.Versions.Items) != 2 || history.Versions.Items[1].ID != hits.Items[0].File.ID {
		t.Fatalf("unexpected file history: %+v", history)
	}

	full := callMCP[struct {
		Data, Encoding string
		Truncated      bool
	}](t, ctx, session, "read_file", map[string]any{"file_id": hits.Items[0].File.ID})
	if full.Encoding != "utf-8" || full.Data != "first version" || full.Truncated {
		t.Fatalf("unexpected file content: %+v", full)
	}
	binary := callMCP[struct {
		Data, Encoding string
		Truncated      bool
	}](t, ctx, session, "read_file", map[string]any{
		"session_id": first.Session.ID, "path": combinedFilePath(t, other, "binary.dat"), "max_bytes": 2,
	})
	if binary.Encoding != "base64" || binary.Data != base64.StdEncoding.EncodeToString([]byte{0, 128}) || !binary.Truncated {
		t.Fatalf("unexpected binary read: %+v", binary)
	}
	diff := callMCP[struct{ Output string }](t, ctx, session, "diff", map[string]any{
		"old_id": history.Versions.Items[1].ID, "new_id": history.Versions.Items[0].ID,
	})
	requireOutput(t, diff.Output, "first version", "second revision contents")

	destination := filepath.Join(c.root, "mcp-restore")
	args := map[string]any{"id": first.Session.ID, "destination": destination}
	restore := callMCP[struct {
		Restored int
		Status   string
	}](t, ctx, session, "restore", args)
	if restore.Status != "completed" || restore.Restored != 2 {
		t.Fatalf("unexpected restore result: %+v", restore)
	}
	assertTree(t, destination, map[string][]byte{
		combinedFilePath(t, c.source, "notes.txt"): []byte("first version"),
		combinedFilePath(t, other, "binary.dat"):   {0, 128, 255},
	})
	single := filepath.Join(c.root, "single")
	writeFile(t, filepath.Join(single, "notes.txt"), []byte("existing file"))
	failedRestore, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "restore", Arguments: map[string]any{
		"id": hits.Items[0].File.ID, "destination": single,
	}})
	must(t, err)
	if !failedRestore.IsError {
		t.Fatal("failed restore should report a tool error")
	}
	var conflict struct{ Status, Error string }
	payload, err := json.Marshal(failedRestore.StructuredContent)
	must(t, err)
	must(t, json.Unmarshal(payload, &conflict))
	if conflict.Status != "failed" || conflict.Error == "" || string(readFile(t, filepath.Join(single, "notes.txt"))) != "existing file" {
		t.Fatalf("restore should preserve existing data: %+v", conflict)
	}
	refresh := callMCP[struct{ Output string }](t, ctx, session, "refresh", nil)
	requireOutput(t, refresh.Output, "0 failed")

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"backup", map[string]any{"wait": true, "timeout": -1}},
		{"backup", map[string]any{"timeout": 1}},
		{"backup_status", map[string]any{"run_id": "unknown"}},
		{"list_sessions", map[string]any{"offset": -1}},
		{"find", map[string]any{"query": "", "directory": "../escape"}},
		{"read_file", map[string]any{"session_id": first.Session.ID, "path": "../escape"}},
	} {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		must(t, err)
		if !result.IsError {
			t.Fatalf("%s should reject %+v", tc.tool, tc.args)
		}
	}
	must(t, session.Close())
	// The server's read connections terminate between operations so normal storage
	// verification can run once the MCP client disconnects.
	c.ok("verify")
}
