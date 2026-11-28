package objectapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type probeReader struct {
	*strings.Reader
	read, closed bool
}

func (r *probeReader) Read(p []byte) (int, error) { r.read = true; return r.Reader.Read(p) }
func (r *probeReader) WriteTo(dst io.Writer) (int64, error) {
	r.read = true
	return r.Reader.WriteTo(dst)
}
func (r *probeReader) Close() error { r.closed = true; return nil }

type probeRepository struct {
	r      Reader
	err    error
	opened string
}

func (r *probeRepository) BeginRequest() (func(), error)  { return func() {}, nil }
func (r *probeRepository) Create(string, io.Reader) error { return errors.New("unexpected create") }
func (r *probeRepository) Sessions() ([]string, error)    { return nil, nil }
func (r *probeRepository) Open(id string) (Reader, error) { r.opened = id; return r.r, r.err }

func TestHeadObjectChecksOpenWithoutReading(t *testing.T) {
	id := strings.Repeat("a", 64) + "B"
	reader := &probeReader{Reader: strings.NewReader("contents")}
	repo := &probeRepository{r: reader}
	response := httptest.NewRecorder()
	Handler(repo).ServeHTTP(response, httptest.NewRequest(http.MethodHead, "/objects/"+id, nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Length") != "8" ||
		response.Header().Get("Content-Type") != "application/octet-stream" || response.Body.Len() != 0 {
		t.Fatalf("incorrect HEAD response: %d, %v, %q", response.Code, response.Header(), response.Body)
	}
	if repo.opened != id || reader.read || !reader.closed {
		t.Fatalf("want open and close without read: id=%q, read=%t, closed=%t", repo.opened, reader.read, reader.closed)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{{fs.ErrNotExist, http.StatusNotFound}, {fs.ErrInvalid, http.StatusInternalServerError}} {
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			repo := &probeRepository{err: tc.err}
			response := httptest.NewRecorder()
			Handler(repo).ServeHTTP(response, httptest.NewRequest(method, "/objects/"+id, nil))
			if response.Code != tc.code || repo.opened != id {
				t.Fatalf("%s did not propagate Open failure %v: HTTP %d, opened %q", method, tc.err, response.Code, repo.opened)
			}
		}
	}
}

type deniedSendfileReader struct {
	*strings.Reader
	payload string
	prefix  int
	err     error
	size    int64
}

func (r *deniedSendfileReader) Close() error { return nil }
func (r *deniedSendfileReader) Size() int64  { return r.size }
func (r *deniedSendfileReader) WriteTo(w io.Writer) (int64, error) {
	// Simulate net/http's prefix accounting without moving the source cursor.
	n, err := io.WriteString(w, r.payload[:r.prefix])
	if err != nil {
		return int64(n), err
	}
	return int64(n), r.err
}

func TestCopyObjectResumesDeniedSendfileAtTransferOffset(t *testing.T) {
	data := strings.Repeat("prefix!", 90) + "remaining"
	for _, tc := range []struct {
		name   string
		prefix int
		err    error
		retry  bool
	}{
		{"zero", 0, os.NewSyscallError("sendfile", syscall.EPERM), true},
		{"http prefix", 512, os.NewSyscallError("sendfile", syscall.EPERM), true},
		{"complete", len(data), os.NewSyscallError("sendfile", syscall.EPERM), false},
		{"sendfile I/O error", 512, os.NewSyscallError("sendfile", syscall.EIO), false},
		{"read permission error", 512, os.NewSyscallError("read", syscall.EPERM), false},
		{"unclassified permission error", 512, syscall.EPERM, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &deniedSendfileReader{Reader: strings.NewReader(data), payload: data, prefix: tc.prefix, err: tc.err, size: int64(len(data))}
			var output bytes.Buffer
			err := copyObject(&output, reader)
			if tc.retry {
				if err != nil || output.String() != data {
					t.Fatalf("sendfile fallback changed payload: %d bytes, %v", output.Len(), err)
				}
			} else if !errors.Is(err, tc.err) || output.String() != data[:tc.prefix] {
				t.Fatalf("error must propagate without retry: %d bytes, %v", output.Len(), err)
			}
		})
	}
}

func TestCopyObjectReportsTruncatedBufferedRetry(t *testing.T) {
	data := "short payload"
	reader := &deniedSendfileReader{
		Reader: strings.NewReader(data), payload: data, prefix: 2,
		err: os.NewSyscallError("sendfile", syscall.EPERM), size: int64(len(data)) + 1,
	}
	var output bytes.Buffer
	if err := copyObject(&output, reader); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected the truncated retry to fail, got %v", err)
	}
}

func TestProbeFallsBackOnTheSameConnectionForLegacyServers(t *testing.T) {
	for _, code := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			id := strings.Repeat("a", 64) + "B"
			methods := make(chan string, 3)
			listener := &memoryListener{connections: make(chan net.Conn), closed: make(chan struct{})}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				methods <- r.Method + " " + r.URL.Path
				switch {
				case r.Method == http.MethodHead:
					w.WriteHeader(code)
				case r.URL.Path == "/objects/"+id:
					io.WriteString(w, strings.Repeat("compressed bytes", 1<<14))
				default:
					io.WriteString(w, "[]")
				}
			})}
			go server.Serve(listener)
			var dials atomic.Int32
			transport := &http.Transport{MaxConnsPerHost: 1, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				if dials.Add(1) > 1 {
					return nil, errors.New("pipe cannot reconnect")
				}
				return listener.dial(ctx, "", "")
			}}
			t.Cleanup(func() {
				transport.CloseIdleConnections()
				server.Close()
				listener.Close()
			})
			c, err := New("http://storage.pipe")
			if err != nil {
				t.Fatal(err)
			}
			c.HTTP = &http.Client{Transport: transport, Timeout: 5 * time.Second}
			if err := c.Probe(id); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Sessions(); err != nil {
				t.Fatalf("legacy GET did not preserve the pipe: %v", err)
			}
			for _, want := range []string{"HEAD /objects/" + id, "GET /objects/" + id, "GET /sessions"} {
				select {
				case got := <-methods:
					if got != want {
						t.Fatalf("request = %q, want %q", got, want)
					}
				default:
					t.Fatalf("missing request %q", want)
				}
			}
			if dials.Load() != 1 {
				t.Fatalf("expected one pipe, got %d", dials.Load())
			}
		})
	}
}

func TestProbeHonorsHeadResponseAndClosesBody(t *testing.T) {
	id := strings.Repeat("b", 64) + "B"
	for _, code := range []int{http.StatusOK, http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			c, err := New("http://example.test")
			if err != nil {
				t.Fatal(err)
			}
			body := &probeReader{Reader: strings.NewReader("")}
			c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodHead || r.URL.Path != "/objects/"+id {
					t.Fatalf("unexpected fallback: %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: code, Body: body}, nil
			})
			err = c.Probe(id)
			switch code {
			case http.StatusOK:
				if err != nil || body.read {
					t.Fatalf("successful HEAD must close without reading: %v, read=%t", err, body.read)
				}
			case http.StatusNotFound:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("HEAD did not preserve missing-object semantics: %v", err)
				}
			default:
				if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), http.StatusText(code)) {
					t.Fatalf("incorrect HEAD error: %v", err)
				}
			}
			if !body.closed {
				t.Fatal("response body was not closed")
			}
		})
	}
}

func TestProbeLegacyGetPreservesMissingObjectError(t *testing.T) {
	c, err := New("http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		code := http.StatusMethodNotAllowed
		if r.Method == http.MethodGet {
			code = http.StatusNotFound
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err := c.Probe(strings.Repeat("a", 64) + "B"); calls != 2 || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("legacy missing object: calls=%d, error=%v", calls, err)
	}
}
