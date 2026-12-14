// Package objectapi provides the only storage transport available to the backup
// agent: full object IDs and opaque bytes, with no repository filesystem access.
package objectapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	base    string
	HTTP    *http.Client
	Context context.Context
}

var storageScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// StorageURL distinguishes network endpoints from local repository paths.
// An explicit HTTP(S) scheme must be a valid URL, even if its slashes are missing.
func StorageURL(address string) (*url.URL, error) {
	// A drive prefix, including C:relative, is a path on Windows.
	scheme := storageScheme.FindString(address)
	if (scheme == "" && !strings.Contains(address, "://")) || (len(scheme) == 2 && !strings.HasPrefix(address[2:], "//")) {
		return nil, nil
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("invalid storage URL %q", address)
	}
	return u, nil
}

func New(address string) (*Client, error) {
	u, err := StorageURL(address)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, fmt.Errorf("invalid storage URL %q", address)
	}
	return &Client{base: strings.TrimRight(u.String(), "/"), HTTP: &http.Client{Timeout: 30 * time.Minute}, Context: context.Background()}, nil
}

// The transport can keep reading after Do returns. Borrow the source for one
// Read at a time so a retry can retire this reader without waiting for Close.
type uploadReader chan io.Reader

func (u uploadReader) Read(p []byte) (int, error) {
	source, ok := <-u
	if !ok {
		return 0, io.EOF
	}
	n, err := source.Read(p)
	u <- source
	return n, err
}

func (c *Client) request(method, path string, body io.ReadSeeker) (*http.Response, error) {
	// A bounded wait prevents an unreachable/busy repository hanging the CLI forever.
	ctx, cancel := context.WithTimeout(c.Context, 30*time.Minute)
	// Keep the context alive while callers consume the response.
	for attempt := 0; ; attempt++ {
		var input io.Reader
		var upload uploadReader
		if body != nil {
			if _, err := body.Seek(0, io.SeekStart); err != nil {
				cancel()
				return nil, err
			}
			upload = make(uploadReader, 1)
			upload <- body
			input = upload
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, input)
		if err != nil {
			cancel()
			return nil, err
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			cancel()
			return nil, err
		}
		if resp.StatusCode != 503 {
			resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
			return resp, nil
		}
		_, drainErr := io.Copy(io.Discard, resp.Body)
		closeErr := resp.Body.Close()
		if err := errors.Join(drainErr, closeErr); err != nil {
			cancel()
			return nil, err
		}
		if upload != nil {
			select {
			case <-upload:
				close(upload)
			case <-ctx.Done():
				cancel()
				return nil, ctx.Err()
			}
		}
		delay := time.Duration(min(attempt+1, 5)) * time.Second
		if seconds, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && seconds >= 0 {
			delay = time.Duration(min(seconds, 30)) * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			cancel()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error { err := b.ReadCloser.Close(); b.cancel(); return err }
func responseError(r *http.Response) error {
	// HTTP/1.1 pipes cannot reconnect: consume the entire response before reuse.
	defer io.Copy(io.Discard, r.Body)
	switch r.StatusCode {
	case 404:
		return fs.ErrNotExist
	case 409:
		return fs.ErrExist
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	detail := strings.TrimSpace(string(b))
	if detail == "" {
		detail = http.StatusText(r.StatusCode)
	}
	return fmt.Errorf("storage HTTP %d: %s", r.StatusCode, detail)
}
func (c *Client) Create(id string, body io.ReadSeeker) error {
	if !ValidID(id) {
		return errors.New("invalid object ID")
	}
	r, err := c.request("PUT", "/objects/"+id, body)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 201 {
		return responseError(r)
	}
	return nil
}
func (c *Client) Get(id string) (io.ReadCloser, error) {
	if !ValidID(id) {
		return nil, errors.New("invalid object ID")
	}
	r, err := c.request("GET", "/objects/"+id, nil)
	if err != nil {
		return nil, err
	}
	if r.StatusCode != 200 {
		defer r.Body.Close()
		return nil, fmt.Errorf("object %s: %w", id, responseError(r))
	}
	return r.Body, nil
}

// Probe confirms that an object is readable without downloading its data.
// Older storage servers require a complete GET before their pipe can be reused.
func (c *Client) Probe(id string) error {
	if !ValidID(id) {
		return errors.New("invalid object ID")
	}
	r, err := c.request(http.MethodHead, "/objects/"+id, nil)
	if err != nil {
		return err
	}
	switch r.StatusCode {
	case http.StatusOK:
		return r.Body.Close()
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		if err := r.Body.Close(); err != nil {
			return err
		}
		body, err := c.Get(id)
		if err != nil {
			return err
		}
		_, readErr := io.Copy(io.Discard, body)
		return errors.Join(readErr, body.Close())
	default:
		err := responseError(r)
		r.Body.Close()
		return fmt.Errorf("object %s: %w", id, err)
	}
}

func (c *Client) Read(id string) ([]byte, error) {
	r, e := c.Get(id)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	return io.ReadAll(r)
}
func (c *Client) Sessions() ([]string, error) {
	r, e := c.request("GET", "/sessions", nil)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, responseError(r)
	}
	var ids []string
	if e = json.NewDecoder(r.Body).Decode(&ids); e != nil {
		return nil, e
	}
	if _, e = io.Copy(io.Discard, r.Body); e != nil {
		return nil, e
	}
	for _, id := range ids {
		if !ValidID(id) || id[64] != 'S' {
			return nil, errors.New("invalid session ID from storage")
		}
	}
	return ids, nil
}

// ZIP reads need random access. Download to scratch, never buffer whole blobs.
type Download struct {
	*os.File
	size int64
}

func (d *Download) Size() int64  { return d.size }
func (d *Download) Close() error { e := d.File.Close(); return errors.Join(e, os.Remove(d.Name())) }
func (c *Client) Open(id string) (*Download, error) {
	r, e := c.Get(id)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	f, e := os.CreateTemp("", "hobalight-download-*")
	if e != nil {
		return nil, e
	}
	n, e := io.Copy(f, r)
	if e != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, e
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, e
	}
	return &Download{File: f, size: n}, nil
}
