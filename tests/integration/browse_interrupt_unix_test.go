//go:build !windows

package integration

import (
	"bytes"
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
)

func TestBrowseInterruptCancelsSessionFetch(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	var first sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		first.Do(func() {
			close(started)
			select {
			case <-req.Context().Done():
				close(canceled)
			case <-release:
			}
		})
	}))
	defer server.Close()
	defer close(release)

	config := filepath.Join(t.TempDir(), "agent.yaml")
	yamlFile(t, config, map[string]string{"storage": server.URL})
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, standaloneAgentBinary, "--config", config, "browse")
	cmd.Env = make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	must(t, cmd.Start())
	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-done
	}()

	select {
	case <-started:
	case <-done:
		t.Fatalf("browse exited before loading sessions: %v\n%s", waitErr, output.String())
	case <-ctx.Done():
		t.Fatal("browse did not request sessions")
	}
	must(t, cmd.Process.Signal(os.Interrupt))
	select {
	case <-done:
		if waitErr != nil {
			t.Fatalf("interrupted browse exited with %v\n%s", waitErr, output.String())
		}
	case <-ctx.Done():
		t.Fatal("interrupted browse did not exit")
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("the session request was left open")
	}
}
