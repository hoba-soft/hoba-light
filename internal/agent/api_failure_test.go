package agent

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type failingObjectTransport struct {
	http.RoundTripper
	suffix string
}

func (f failingObjectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, f.suffix) {
		return nil, errors.New("injected object upload failure")
	}
	return f.RoundTripper.RoundTrip(r)
}
func TestObjectUploadFailuresNeverComplete(t *testing.T) {
	for _, kind := range []string{"B", "F", "S"} {
		t.Run(kind, func(t *testing.T) {
			s := newStore(t, filepath.Join(t.TempDir(), "store"))
			source := filepath.Join(t.TempDir(), "file")
			writeFile(t, source, []byte("payload"))
			s.client.HTTP.Transport = failingObjectTransport{s.client.HTTP.Transport, kind}
			_, err := s.backup(source)
			if ExitCode(err) != 1 {
				t.Fatalf("storage failure classified as %d: %v", ExitCode(err), err)
			}
			ids, err := s.client.Sessions()
			must(t, err)
			for _, id := range ids {
				var session Session
				must(t, s.read(id, 'S', &session))
				if session.Status != sessionFailed {
					t.Fatalf("published successful session: %+v", session)
				}
			}
		})
	}
}
