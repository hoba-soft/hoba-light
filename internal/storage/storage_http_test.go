package storage

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func apiFixture(t *testing.T) (*Storage, *repositoryAPI, *objectapi.Client) {
	t.Helper()
	owner := newStore(t, t.TempDir())
	repo := &repositoryAPI{store: owner}
	wire, stop := objectapi.LocalHTTP(repo)
	client, err := objectapi.New("http://storage.test")
	must(t, err)
	client.HTTP = wire
	t.Cleanup(func() { stop(); repo.close() })
	return owner, repo, client
}
func TestHTTPImmutableOpaqueObjects(t *testing.T) {
	_, repo, client := apiFixture(t)
	// Even an S object is opaque to the API: deliberately not valid YAML.
	id := hash([]byte("name")) + "S"
	data := []byte{0, 255, 1, '[', ':'}
	must(t, client.Create(id, bytes.NewReader(data)))
	got, err := client.Read(id)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("object altered")
	}
	for _, other := range [][]byte{data, []byte("different")} {
		if e := client.Create(id, bytes.NewReader(other)); !errors.Is(e, fs.ErrExist) {
			t.Fatalf("overwrite accepted: %v", e)
		}
	}
	got, err = client.Read(id)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("conflict changed bytes")
	}
	ids, err := client.Sessions()
	must(t, err)
	if len(ids) != 1 || ids[0] != id {
		t.Fatal(ids)
	}
	missing := hash([]byte("missing")) + "B"
	if _, err = client.Read(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"PUT", "/objects/" + id + "?force=true", 400}, {"DELETE", "/objects/" + id, 405}, {"GET", "/objects/" + id[:8], 400}, {"GET", "/objects/../../store.yaml", 400}, {"POST", "/sessions", 405},
	} {
		w := httptest.NewRecorder()
		objectapi.Handler(repo).ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader("x")))
		if w.Code != tc.status {
			t.Fatalf("%s: %d", tc.path, w.Code)
		}
	}
}
func TestHTTPConcurrentCreate(t *testing.T) {
	_, _, c := apiFixture(t)
	id := hash([]byte("race")) + "B"
	results := make(chan error, 20)
	for i := 0; i < cap(results); i++ {
		go func() { results <- c.Create(id, strings.NewReader("bytes")) }()
	}
	successes := 0
	for i := 0; i < cap(results); i++ {
		err := <-results
		if err == nil {
			successes++
		} else if !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful creates: %d", successes)
	}
}
func TestHTTPBusyRetryAndCancellation(t *testing.T) {
	_, repo, c := apiFixture(t)
	resume := repo.pause()
	var cancel context.CancelFunc
	c.Context, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Sessions(); err == nil {
		t.Fatal("busy storage succeeded")
	}
	if time.Since(start) > time.Second {
		t.Fatal("retry ignored cancellation")
	}
	c.Context = context.Background()
	go func() { time.Sleep(50 * time.Millisecond); resume() }()
	ids, err := c.Sessions()
	must(t, err)
	if len(ids) != 0 {
		t.Fatal(ids)
	}
}
func TestAPIProtectsObjectsBetweenRequests(t *testing.T) {
	owner, repo, c := apiFixture(t)
	id := hash([]byte("unpublished")) + "B"
	must(t, c.Create(id, strings.NewReader("data")))
	if release, err := owner.beginGC(); err == nil {
		release()
		t.Fatal("GC allowed between uploads")
	}
	resume := repo.pause()
	release, err := owner.beginGC()
	must(t, err)
	release()
	resume()
	got, err := c.Read(id)
	must(t, err)
	if string(got) != "data" {
		t.Fatal("object lost")
	}
}
func TestHTTPDownloadUsesTemporaryFileAndCleansUp(t *testing.T) {
	_, _, c := apiFixture(t)
	id := hash([]byte("large")) + "B"
	data := bytes.Repeat([]byte("abcdef"), 1<<18)
	must(t, c.Create(id, bytes.NewReader(data)))
	file, err := c.Open(id)
	must(t, err)
	name := file.Name()
	if file.Size() != int64(len(data)) {
		t.Fatal(file.Size())
	}
	part := make([]byte, 7)
	_, err = file.ReadAt(part, 123)
	must(t, err)
	if !bytes.Equal(part, data[123:130]) {
		t.Fatal("random access differs")
	}
	must(t, file.Close())
	if _, err = os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("download leaked")
	}
}
func TestHTTPAbortedUploadDoesNotPublish(t *testing.T) {
	owner, repo, _ := apiFixture(t)
	id := hash([]byte("failed upload")) + "B"
	req := httptest.NewRequest("PUT", "/objects/"+id, brokenCreateReader{})
	w := httptest.NewRecorder()
	objectapi.Handler(repo).ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatal(w.Code)
	}
	if _, err := owner.backend.Read(objectKey(id)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("partial upload published")
	}
}
func TestLocalTransportCloseIsIdempotent(t *testing.T) {
	owner := newStore(t, t.TempDir())
	repo := &repositoryAPI{store: owner}
	wire, stop := objectapi.LocalHTTP(repo)
	client, err := objectapi.New("http://storage.test")
	must(t, err)
	client.HTTP = wire
	_, err = client.Sessions()
	must(t, err)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); stop() }()
	}
	wg.Wait()
	repo.close()
	if _, err = client.Sessions(); err == nil {
		t.Fatal("closed transport accepted request")
	}
}

func TestHTTPMaintenanceBeforeFirstRequest(t *testing.T) {
	owner, _, c := apiFixture(t)
	release, err := owner.beginGC()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	c.Context = ctx
	if _, err = c.Sessions(); err == nil {
		t.Fatal("request bypassed existing maintenance")
	}
	release()
	c.Context = context.Background()
	_, err = c.Sessions()
	must(t, err)
}

func TestEmbeddedStorageReleasesRepository(t *testing.T) {
	root := t.TempDir()
	client, stop, err := OpenEmbedded(context.Background(), filepath.Join(root, storeMarker))
	must(t, err)
	firstStop := stop
	t.Cleanup(func() { must(t, firstStop()) })
	id := hash([]byte("embedded")) + "B"
	must(t, client.Create(id, strings.NewReader("opaque bytes")))
	must(t, stop())

	client, stop, err = OpenEmbedded(context.Background(), filepath.Join(root, storeMarker))
	must(t, err)
	defer func() { must(t, stop()) }()
	got, err := client.Read(id)
	must(t, err)
	if string(got) != "opaque bytes" {
		t.Fatalf("restored %q", got)
	}
}
