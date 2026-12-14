package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpBackupArgs struct {
	Wait    bool   `json:"wait,omitempty" jsonschema:"Wait for the final backup status. Defaults to false."`
	Timeout int64  `json:"timeout,omitempty" jsonschema:"Maximum seconds to wait with wait=true. Zero waits until completion. The backup continues after timeout."`
	Source  string `json:"source,omitempty" jsonschema:"Optional local file or directory. Defaults to every configured source"`
	Comment string `json:"comment,omitempty"`
}

type mcpBackupStatusArgs struct {
	RunID string `json:"run_id"`
}

type mcpBackupProgress struct {
	Processed  int    `json:"processed"`
	Total      int    `json:"total" jsonschema:"Files discovered across all sources so far"`
	Scanning   bool   `json:"scanning" jsonschema:"True while scanning or while more sources remain to scan"`
	Current    string `json:"current,omitempty"`
	Errors     int    `json:"errors"`
	AddedBytes int64  `json:"added_bytes"`
}

type mcpBackupStatus struct {
	RunID    string             `json:"run_id"`
	Status   string             `json:"status"`
	Progress *mcpBackupProgress `json:"progress,omitempty"`
	Session  *mcpSession        `json:"session,omitempty"`
	Error    string             `json:"error,omitempty"`
}

type backupJobs struct {
	mu      sync.Mutex
	active  chan struct{}
	cancel  context.CancelFunc
	closed  bool
	history []string
	results map[string]mcpBackupStatus
}

func (j *backupJobs) start(lifetime context.Context, work func(context.Context, func(progressUpdate)) (*mcpSession, error)) (mcpBackupStatus, <-chan struct{}, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return mcpBackupStatus{}, nil, errors.New("MCP server is closing")
	}
	if err := lifetime.Err(); err != nil {
		return mcpBackupStatus{}, nil, err
	}
	if j.active != nil {
		return mcpBackupStatus{}, nil, errors.New("an MCP backup is already running")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return mcpBackupStatus{}, nil, err
	}
	id := hex.EncodeToString(random[:])
	initial := mcpBackupStatus{RunID: id, Status: "running"}
	if j.results == nil {
		j.results = make(map[string]mcpBackupStatus)
	}
	const retainedRuns = 32
	if len(j.history) == retainedRuns {
		delete(j.results, j.history[0])
		j.history = j.history[1:]
	}
	j.history = append(j.history, id)
	j.results[id] = initial
	j.active = make(chan struct{})
	ctx, cancel := context.WithCancel(lifetime)
	j.cancel = cancel
	go func() {
		defer cancel()
		session, err := work(ctx, func(update progressUpdate) {
			j.mu.Lock()
			status := j.results[id]
			status.Progress = &mcpBackupProgress{
				Processed: update.done, Total: update.total, Current: portable(update.current),
				Errors: update.errors, AddedBytes: update.addedBytes, Scanning: update.scanning,
			}
			j.results[id] = status
			j.mu.Unlock()
		})
		j.mu.Lock()
		defer j.mu.Unlock()
		status := j.results[id]
		status.Session = session
		switch {
		case session != nil:
			status.Status = session.Status
		case errors.Is(err, context.Canceled):
			status.Status = "canceled"
		case err != nil:
			status.Status = sessionFailed
		default:
			status.Status = sessionCompleted
		}
		if err != nil {
			status.Error = err.Error()
		}
		j.results[id] = status
		close(j.active)
		j.active = nil
		j.cancel = nil
	}()
	return initial, j.active, nil
}

func (j *backupJobs) status(id string) (mcpBackupStatus, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	status, ok := j.results[id]
	if !ok {
		return status, errors.New("unknown backup run ID")
	}
	return status, nil
}

func (j *backupJobs) close() {
	j.mu.Lock()
	j.closed = true
	done := j.active
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (a *agentMCP) backup(ctx context.Context, req *mcp.CallToolRequest, args mcpBackupArgs) (mcpBackupStatus, error) {
	if args.Timeout < 0 || args.Timeout > int64((1<<63-1)/time.Second) || (!args.Wait && args.Timeout != 0) {
		return mcpBackupStatus{}, errors.New("timeout must be a non-negative number of seconds and requires wait=true")
	}
	if a.config.Encryption.Pending() {
		return mcpBackupStatus{}, errors.New("encryption must be initialized by an interactive backup")
	}
	if err := ctx.Err(); err != nil {
		return mcpBackupStatus{}, err
	}
	if args.Source == "" && len(a.config.Directories) == 0 {
		return mcpBackupStatus{}, errors.New("no backup sources configured; specify source")
	}
	lifetime := a.lifetime
	if lifetime == nil {
		lifetime = context.Background()
	}
	initial, done, err := a.jobs.start(lifetime, func(ctx context.Context, report func(progressUpdate)) (_ *mcpSession, err error) {
		agent, closeStorage, err := openConfiguredAgent(ctx, a.config, a.transport)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, closeStorage()) }()
		saved, backupErr := agent.runBackup(a.config.Directories, args.Source, args.Comment, io.Discard, io.Discard, report)
		if saved.id == "" {
			return nil, backupErr
		}
		result := describeMCPSession(saved.id, saved.session)
		return &result, backupErr
	})
	if err != nil || !args.Wait {
		return initial, err
	}
	return a.jobs.wait(ctx, initial.RunID, done, time.Duration(args.Timeout)*time.Second, req)
}

// A timeout bounds the call only. The worker belongs to the server lifetime.
func (j *backupJobs) wait(ctx context.Context, id string, done <-chan struct{}, timeout time.Duration, req *mcp.CallToolRequest) (mcpBackupStatus, error) {
	var deadline, tick <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	token := req.Params.GetProgressToken()
	if token != nil {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	last := -1
	for {
		select {
		case <-ctx.Done():
			return mcpBackupStatus{}, ctx.Err()
		case <-done:
		case <-deadline:
			return j.status(id)
		case <-tick:
		}
		status, err := j.status(id)
		if p := status.Progress; token != nil && p != nil && p.Processed > last {
			last = p.Processed
			update := &mcp.ProgressNotificationParams{ProgressToken: token, Progress: float64(last), Message: p.Current}
			if !p.Scanning {
				update.Total = float64(p.Total)
			}
			_ = req.Session.NotifyProgress(ctx, update)
		}
		if err != nil || status.Status != "running" {
			return status, err
		}
	}
}

func (a *agentMCP) backupStatus(_ context.Context, args mcpBackupStatusArgs) (mcpBackupStatus, error) {
	return a.jobs.status(args.RunID)
}
