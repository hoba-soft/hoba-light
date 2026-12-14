package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type agentMCP struct {
	transport Transport
	config    Config
	lifetime  context.Context
	jobs      backupJobs
}

func runMCP(config Config, transport Transport) error {
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	lifetime, cancel := context.WithCancel(signals)
	defer cancel()
	a := &agentMCP{config: config, lifetime: lifetime, transport: transport}
	server := a.server()
	// SDK shutdown waits for in-flight handlers. Treat stdin EOF as the
	// same cancellation boundary as a signal so their storage IO can stop.
	err := server.Run(lifetime, &mcp.IOTransport{
		Reader: mcpInput{ReadCloser: os.Stdin, cancel: cancel},
		Writer: &mcpOutput{ctx: lifetime, writer: os.Stdout},
	})
	a.jobs.close()
	if errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

type mcpInput struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r mcpInput) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil {
		r.cancel()
	}
	return n, err
}

type mcpOutput struct {
	ctx    context.Context
	writer io.Writer
	mu     sync.Mutex
}

func (w *mcpOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}

	// The inherited pipe may not support deadlines. A stalled client must
	// not prevent process shutdown. Keep at most one outstanding write, and
	// own its bytes if cancellation lets the caller return before it does.
	type writeResult struct {
		n   int
		err error
	}
	data := bytes.Clone(p)
	done := make(chan writeResult, 1)
	go func() {
		n, err := w.writer.Write(data)
		done <- writeResult{n, err}
	}()
	select {
	case result := <-done:
		return result.n, result.err
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

func (*mcpOutput) Close() error { return nil }

func (a *agentMCP) server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: a.transport.Client, Version: Version()}, nil)
	destructive := false
	mcp.AddTool(server, &mcp.Tool{
		Name: "backup", Description: "Back up configured sources or one path. Set wait=true to wait for completion. If still running, poll backup_status with run_id.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args mcpBackupArgs) (*mcp.CallToolResult, mcpBackupStatus, error) {
		status, err := a.backup(ctx, req, args)
		return nil, status, err
	})
	addAgentTool(server, "backup_status", "Get backup progress and the resulting session ID and source outcomes.", true, a.backupStatus)
	addAgentTool(server, "list_sessions", "List backup sessions from newest to oldest.", true, agentTool(a, listMCPSessions))
	addAgentTool(server, "list_files", "List paths and file IDs in a backup session, optionally below a directory.", true, agentTool(a, listMCPFiles))
	addAgentTool(server, "find", "Search filenames and session comments.", true, agentTool(a, findMCPFiles))
	addAgentTool(server, "file_history", "List versions of a file by original absolute path or by session and relative file path.", true, agentTool(a, mcpFileHistory))
	addAgentTool(server, "read_file", "Read a bounded portion of a file version as text or base64.", true, agentTool(a, readMCPFile))
	addAgentTool(server, "diff", "Compare two sessions, directories or file versions.", true, agentTool(a, mcpDiff))
	registerMCPRestore(server, a)
	addAgentTool(server, "refresh", "Rebuild the agent's local session cache.", false, agentTool(a, refreshMCP))
	addAgentTool(server, "info", "Show the active agent configuration and transport.", true, a.info)
	return server
}

func addAgentTool[In, Out any](server *mcp.Server, name, description string, readOnly bool, action func(context.Context, In) (Out, error)) {
	destructive := name == "refresh"
	mcp.AddTool(server, &mcp.Tool{
		Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &destructive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args In) (*mcp.CallToolResult, Out, error) {
		value, err := action(ctx, args)
		return nil, value, err
	})
}

// Scope each connection to an operation so an idle MCP process does not hold
// the storage process open or block maintenance.
func agentTool[In, Out any](a *agentMCP, call func(context.Context, *Agent, In) (Out, error)) func(context.Context, In) (Out, error) {
	return func(ctx context.Context, args In) (_ Out, err error) {
		var zero Out
		// The SDK waits for in-flight calls during shutdown. Cancel their IO
		// when the server is signaled, even if the MCP client keeps stdin open.
		if a.lifetime != nil {
			if err := a.lifetime.Err(); err != nil {
				return zero, err
			}
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(a.lifetime, cancel)
			defer stop()
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		agent, closeStorage, err := openConfiguredAgent(ctx, a.config, a.transport)
		if err != nil {
			return zero, err
		}
		defer func() { err = errors.Join(err, closeStorage()) }()
		return call(ctx, agent, args)
	}
}

type mcpInfo struct {
	Version   string `json:"version"`
	Config    string `json:"config"`
	Storage   string `json:"storage"`
	Transport string `json:"transport"`
}

func (a *agentMCP) info(context.Context, struct{}) (mcpInfo, error) {
	return mcpInfo{Version: Version(), Config: a.config.Path, Storage: a.config.Endpoint(), Transport: a.transport.Name}, nil
}
