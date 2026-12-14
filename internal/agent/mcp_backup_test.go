package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
	"github.com/hoba-soft/hoba-light/internal/storage"
)

func TestMCPBackupJobsKeepProgressUntilTheSessionIsPublished(t *testing.T) {
	var jobs backupJobs
	reported := make(chan struct{})
	finish := make(chan struct{})
	defer jobs.close()
	workerFinish := finish
	initial, done, err := jobs.start(context.Background(), func(_ context.Context, report func(progressUpdate)) (*mcpSession, error) {
		report(progressUpdate{done: 3, total: 4, addedBytes: 51, scanning: true})
		close(reported)
		<-workerFinish
		return &mcpSession{ID: "saved", Status: sessionCompletedWithErrors}, errors.New("one source was unavailable")
	})
	must(t, err)
	defer func() {
		if finish != nil {
			close(finish)
		}
	}()
	<-reported
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	progress, err := jobs.wait(context.Background(), initial.RunID, done, time.Millisecond, req)
	must(t, err)
	if progress.RunID != initial.RunID || progress.Status != "running" || progress.Session != nil || progress.Progress.Processed != 3 || progress.Progress.Total != 4 || !progress.Progress.Scanning || progress.Progress.AddedBytes != 51 {
		t.Fatalf("unexpected progress: %+v", progress)
	}
	if _, _, err := jobs.start(context.Background(), nil); err == nil {
		t.Fatal("a second backup should not start while the first is running")
	}
	close(finish)
	finish = nil
	jobs.close()
	result, err := jobs.wait(context.Background(), initial.RunID, done, 0, req)
	must(t, err)
	if result.Status != sessionCompletedWithErrors || result.Session.ID != "saved" || result.Error == "" {
		t.Fatalf("partial result lost its saved session: %+v", result)
	}
	if _, _, err := jobs.start(context.Background(), nil); err == nil {
		t.Fatal("starting a backup after closing should fail")
	}
}

func TestBackupCancellationBeforePublishing(t *testing.T) {
	root := t.TempDir()
	agent := newStore(t, filepath.Join(root, "storage"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.client.Context = ctx

	saved, err := agent.runBackup(nil, source, "", io.Discard, io.Discard, func(update progressUpdate) {
		if update.scanning && update.total == 1 {
			cancel()
		}
	})
	if saved.id != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled run: session %q, error %v", saved.id, err)
	}
	agent.client.Context = context.Background()
	ids, err := agent.client.Sessions()
	must(t, err)
	if len(ids) != 0 {
		t.Fatalf("canceled run published %v", ids)
	}
}

func TestMCPBackupKeepsAcknowledgedSessionWhenCacheReadFails(t *testing.T) {
	root := t.TempDir()
	storeRoot := filepath.Join(root, "storage")
	store, err := storage.Open(storeRoot)
	must(t, err)
	repo, closeRepo := store.API()
	defer closeRepo()
	handler := objectapi.Handler(repo)
	var stored atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/objects/") && strings.HasSuffix(r.URL.Path, "S") {
			switch r.Method {
			case http.MethodPut:
				handler.ServeHTTP(w, r)
				stored.Store(true)
				return
			case http.MethodGet:
				if stored.Load() {
					http.Error(w, "session read unavailable", http.StatusBadGateway)
					return
				}
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	source := filepath.Join(root, "source.txt")
	writeFile(t, source, []byte("data"))
	agent := agentMCP{
		config: Config{Storage: server.URL, Path: filepath.Join(root, "config.yaml")},
		transport: Transport{Source: sourceplugin.Embedded, Connect: func(ctx context.Context, endpoint string) (*objectapi.Client, string, func() error, error) {
			client, err := objectapi.New(endpoint)
			if err != nil {
				return nil, "", nil, err
			}
			client.Context = ctx
			client.HTTP = server.Client()
			return client, "", func() error { return nil }, nil
		}},
	}
	defer agent.jobs.close()
	started, err := agent.backup(context.Background(), nil, mcpBackupArgs{Source: source, Comment: "acked"})
	must(t, err)
	agent.jobs.mu.Lock()
	done := agent.jobs.active
	agent.jobs.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("backup did not complete")
		}
	}
	status, err := agent.jobs.status(started.RunID)
	must(t, err)
	if status.Status != sessionCompleted || status.Error != "" || status.Session == nil || status.Session.Comment != "acked" {
		t.Fatalf("confirmed backup reported as failed: %+v", status)
	}
	id := status.Session.ID
	if !objectapi.ValidID(id) {
		t.Fatalf("invalid saved session ID %q", id)
	}
	_, err = os.Stat(filepath.Join(storeRoot, "objects", id[:2], id))
	must(t, err)
}
