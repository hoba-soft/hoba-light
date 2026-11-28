package agent

import (
	"errors"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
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
