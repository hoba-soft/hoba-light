//go:build darwin || linux

package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func replaceWithFIFO(path string) error {
	if err := os.Remove(path); err != nil {
		return err
	}
	return unix.Mkfifo(path, 0600)
}

// On a regression, cancel the operation and explicitly release a blocked FIFO
// open before failing the test. A failure must not leave an I/O worker behind.
func awaitFIFOResult[T any](t *testing.T, fifo string, cancel context.CancelFunc, result <-chan T) T {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(2 * time.Second):
	}
	cancel()
	reader, err := unix.Open(fifo, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	must(t, err)
	defer unix.Close(reader)
	writer, err := unix.Open(fifo, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	must(t, err)
	defer unix.Close(writer)
	select {
	case <-result:
		t.Fatal("operation waited for a FIFO writer")
	case <-time.After(2 * time.Second):
		t.Fatal("operation did not finish after cancellation and releasing the FIFO")
	}
	var zero T
	return zero
}

func TestBackupRejectsSourceReplacedWithFIFOWhileLookingUpMetadata(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "source")
	writeFile(t, name, []byte("original source"))
	scanned, err := os.Stat(name)
	must(t, err)
	s := newStore(t, filepath.Join(root, "store"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.client.Context = ctx
	transport := s.client.HTTP.Transport
	var swapOnce sync.Once
	swap := make(chan error, 1)
	s.client.HTTP.Transport = backupProbeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "F") {
			swapOnce.Do(func() { swap <- replaceWithFIFO(name) })
		}
		return transport.RoundTrip(r)
	})

	type outcome struct {
		id  string
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		id, err := s.backupFile(name, scanned)
		done <- outcome{id, err}
	}()
	select {
	case err := <-swap:
		must(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("backup did not reach the metadata lookup")
	}
	got := awaitFIFOResult(t, name, cancel, done)
	if !isSourceFailure(got.err) {
		t.Fatalf("expected source failure, got %v", got.err)
	}
	var recorded File
	must(t, s.read(got.id, 'F', &recorded))
	if !strings.Contains(recorded.Error, errNotRegularFile.Error()) || len(recorded.ContentChunks()) != 0 {
		t.Fatalf("FIFO must only produce failure metadata: %+v", recorded)
	}
}

func TestRestoreRejectsTargetReplacedWithFIFOAfterLstat(t *testing.T) {
	name := filepath.Join(t.TempDir(), "target")
	writeFile(t, name, []byte("prior restored file"))
	scanned, err := os.Lstat(name)
	must(t, err)
	must(t, replaceWithFIFO(name))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- matchRestoredFile(ctx, name, scanned, File{}, time.Time{}) }()
	if got := awaitFIFOResult(t, name, cancel, done); !errors.Is(got, errNotRegularFile) {
		t.Fatalf("expected FIFO to be rejected before read, got %v", got)
	}
}
