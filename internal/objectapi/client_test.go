package objectapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestURLValidation(t *testing.T) {
	for _, address := range []string{"http://localhost:1234", "https://example.test/storage"} {
		if _, err := New(address); err != nil {
			t.Fatal(err)
		}
	}
	for _, address := range []string{"ftp://x", "http:///path", "/local", "https://x?a=b", "https://x/#part", "http://user:pass@x", "https://x/base?", "http://:8080"} {
		if _, err := New(address); err == nil {
			t.Fatalf("accepted %q", address)
		}
	}
}
func TestStorageURLKeepsLocalPaths(t *testing.T) {
	for _, path := range []string{"./storage", "/var/lib/storage", `C:\backups`, "C:/backups", "C:relative", "./path:with-colon", `\\fileserver\share`} {
		if u, err := StorageURL(path); u != nil || err != nil {
			t.Fatalf("local path %q became a URL: %v, %v", path, u, err)
		}
	}
	for _, address := range []string{"ftp:archive", "file:/tmp/store", "s3://bucket", "https:localhost"} {
		if _, err := StorageURL(address); err == nil {
			t.Fatalf("treated %q as local", address)
		}
	}
	u, err := StorageURL("HtTpS://example.test/storage")
	if err != nil || u == nil || u.String() != "https://example.test/storage" {
		t.Fatalf("mixed-case scheme: %v, %v", u, err)
	}
}

func TestRetryRewindsUploadAndKeepsSameAPI(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			c, err := New(scheme + "://example.test/base")
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			id := strings.Repeat("a", 64) + "B"
			c.HTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "PUT" || r.URL.Path != "/base/objects/"+id || r.URL.Scheme != scheme {
					t.Fatal(r.URL)
				}
				b, err := io.ReadAll(r.Body)
				if err != nil || string(b) != "payload" {
					t.Fatalf("body %q %v", b, err)
				}
				status := 201
				if calls == 1 {
					status = 503
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"0"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			if err = c.Create(id, bytes.NewReader([]byte("payload"))); err != nil {
				t.Fatal(err)
			}
			if calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}
func TestInvalidIDsNeverReachTransport(t *testing.T) {
	c, _ := New("http://example.test")
	c.Context = context.Background()
	c.HTTP = &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { t.Fatal("invalid ID sent"); return nil, nil })}
	for _, id := range []string{"abcdefgh", "../x", strings.Repeat("a", 64) + "X"} {
		if _, err := c.Get(id); err == nil {
			t.Fatal(id)
		}
		if err := c.Create(id, strings.NewReader("x")); err == nil {
			t.Fatal(id)
		}
	}
}

func TestRetryDetachesPreviousUpload(t *testing.T) {
	c, _ := New("http://example.test")
	retry := make(chan struct{})
	done := make(chan struct{})
	first := true
	c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if first {
			first = false
			// A RoundTripper may still consume the body after returning a response.
			go func() {
				defer close(done)
				defer r.Body.Close()
				<-retry
				_, _ = io.Copy(io.Discard, r.Body)
			}()
			return &http.Response{StatusCode: 503, Header: http.Header{"Retry-After": {"0"}}, Body: http.NoBody}, nil
		}
		defer r.Body.Close()
		close(retry)
		<-done
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "payload" {
			t.Fatalf("retry received %q, %v", data, err)
		}
		return &http.Response{StatusCode: 201, Body: http.NoBody}, nil
	})
	if err := c.Create(strings.Repeat("a", 64)+"B", strings.NewReader("payload")); err != nil {
		t.Fatal(err)
	}
}

func TestLostSessionPutAcknowledgement(t *testing.T) {
	c, _ := New("http://example.test")
	id := strings.Repeat("a", 64) + "S"
	var committed []byte
	c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/objects/"+id {
			t.Fatal(r.URL)
		}
		if r.Method == http.MethodGet {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(committed))}, nil
		}
		defer r.Body.Close()
		if r.Method != http.MethodPut {
			t.Fatal(r.Method)
		}
		if committed != nil {
			return &http.Response{StatusCode: 409, Body: http.NoBody}, nil
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		committed = data
		return nil, io.ErrUnexpectedEOF
	})
	if err := c.Create(id, strings.NewReader("session")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost acknowledgement: %v", err)
	}
	if err := c.Create(id, strings.NewReader("replacement")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("retry: %v", err)
	}
	if got, err := c.Read(id); err != nil || string(got) != "session" {
		t.Fatalf("committed session: %q, %v", got, err)
	}
}

type blockedUpload struct {
	io.ReadSeeker
	started, release chan struct{}
}

func (b blockedUpload) Read(p []byte) (int, error) {
	close(b.started)
	<-b.release
	return b.ReadSeeker.Read(p)
}

func TestCancelRetryDuringUploadRead(t *testing.T) {
	c, _ := New("http://example.test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Context = ctx
	body := blockedUpload{strings.NewReader("payload"), make(chan struct{}), make(chan struct{})}
	c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		go func() {
			defer r.Body.Close()
			_, _ = r.Body.Read(make([]byte, 1))
		}()
		<-body.started
		cancel()
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})
	result := make(chan error, 1)
	go func() { result <- c.Create(strings.Repeat("a", 64)+"B", body) }()
	defer close(body.release)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled upload: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation blocked on upload reader")
	}
}
