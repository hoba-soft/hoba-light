//go:build !windows

package integration

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func TestStorageSIGTERMReleasesWriterGuard(t *testing.T) {
	c := newCLI(t)
	config := filepath.Join(c.root, "storage.conf")
	yamlFile(t, config, Config{Storage: c.storage})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, storageBinary, "--config", config, "serve", "--transport", "tcp")
	command.Dir = c.root
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "HOBALIGHT_") {
			command.Env = append(command.Env, env)
		}
	}
	output, err := command.StdoutPipe()
	must(t, err)
	must(t, command.Start())
	defer func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	reader := bufio.NewScanner(output)
	if !reader.Scan() {
		t.Fatalf("storage did not announce its address: %v", reader.Err())
	}
	client, err := objectapi.New(reader.Text())
	must(t, err)
	client.Context = ctx
	_, err = client.Sessions()
	must(t, err)
	guards, err := filepath.Glob(filepath.Join(c.storage, ".backup-*"))
	must(t, err)
	if len(guards) == 0 {
		t.Fatal("request did not acquire a writer guard")
	}

	must(t, command.Process.Signal(syscall.SIGTERM))
	must(t, command.Wait())
	c.ok("verify")
}
