package agent

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type backupProbeTransport func(*http.Request) (*http.Response, error)

func (f backupProbeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUnchangedBackupVerifiesExistingBlobs(t *testing.T) {
	a, _, _, blob := verifyFixture(t)
	transport := a.client.HTTP.Transport
	var checks atomic.Int32
	a.client.HTTP.Transport = backupProbeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/objects/"+blob {
			if r.Method != http.MethodGet {
				return nil, errors.New("unchanged backup tried to replace an existing blob")
			}
			checks.Add(1)
		}
		return transport.RoundTrip(r)
	})
	var summary backupSummary
	_, err := a.backupWithSummary(filepath.Join(filepath.Dir(a.localRoot), "source"), &summary)
	must(t, err)
	if checks.Load() < 1 || summary.reused != 1 || summary.writes != 0 {
		t.Fatalf("unexpected unchanged backup: %d blob reads, %+v", checks.Load(), summary)
	}
}

// A slow storage request must not stall discovery with a single file worker.
func TestBackupDiscoversAllFilesWhileWorkerIsBusy(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	for _, name := range []string{"a", "b", "c", "d"} {
		writeFile(t, filepath.Join(source, name), []byte(name))
	}
	a := newStore(t, filepath.Join(root, "storage"))
	a.workers = 1
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	a.client.Context = ctx

	started := make(chan struct{})
	scanned := make(chan struct{})
	transport := a.client.HTTP.Transport
	var first sync.Once
	a.client.HTTP.Transport = backupProbeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut {
			first.Do(func() {
				close(started)
				select {
				case <-scanned:
				case <-ctx.Done():
				}
			})
		}
		return transport.RoundTrip(r)
	})
	a.progress = func(p progressUpdate) {
		if !p.scanning && p.total == 4 && p.done == 0 {
			close(scanned)
		}
	}
	id, err := a.backup(source)
	must(t, err)
	select {
	case <-started:
	default:
		t.Fatal("no files reached storage")
	}
	select {
	case <-scanned:
	default:
		t.Fatal("discovery did not finish independently of the worker")
	}
	_, files, err := a.sessionFiles(id)
	must(t, err)
	if len(files) != 4 {
		t.Fatalf("got %d files, want 4", len(files))
	}
}
