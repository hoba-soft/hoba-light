package objectapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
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
