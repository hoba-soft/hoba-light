//go:build !windows

package integration

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInterruptedCombinedBackupReleasesWriterGuard(t *testing.T) {
	c := newCLI(t)
	original := []byte("the previous backup")
	writeFile(t, filepath.Join(c.source, "old.txt"), original)
	c.ok("backup", c.source)
	session := c.refs()[0].Session
	newFile, err := os.Create(filepath.Join(c.source, "large.bin"))
	must(t, err)
	must(t, newFile.Truncate(256<<20))
	must(t, newFile.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	config := filepath.Join(c.root, "agent.yaml")
	yamlFile(t, config, Config{Storage: c.storage, Workers: 1})
	cmd := exec.CommandContext(ctx, testBinary, "--config", config, c.source)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		if done != nil {
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		guards, err := filepath.Glob(filepath.Join(c.storage, ".backup-*"))
		must(t, err)
		if len(guards) != 0 {
			break
		}
		select {
		case err := <-done:
			done = nil
			t.Fatalf("backup exited before it acquired a guard: %v\n%s", err, output.String())
		case <-ctx.Done():
			t.Fatal("backup never acquired a guard")
		case <-ticker.C:
		}
	}
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	err = <-done
	done = nil
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(output.String(), "context canceled") {
		t.Fatalf("expected a graceful backup cancellation, got %v\n%s", err, output.String())
	}
	guards, err := filepath.Glob(filepath.Join(c.storage, ".backup-*"))
	must(t, err)
	if len(guards) != 0 {
		t.Fatalf("stale backup guards: %v", guards)
	}
	refs := c.refs()
	if len(refs) != 1 || refs[0].Session != session {
		t.Fatalf("interrupted backup changed the session inventory: %v", refs)
	}
	dest := filepath.Join(c.root, "restore")
	c.ok("restore-to", session, ".", dest)
	assertTree(t, dest, map[string][]byte{"old.txt": original})
	c.ok("verify")
}
