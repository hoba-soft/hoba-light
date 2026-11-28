package agent

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefreshOwnsOnlyAgentCache(t *testing.T) {
	s, sid, _, _ := verifyFixture(t)
	before := readFile(t, s.object(sid))
	for _, kind := range []string{"missing", "corrupt", "outdated"} {
		t.Run(kind, func(t *testing.T) {
			name := filepath.Join(s.cacheDir, sid+".yaml")
			switch kind {
			case "missing":
				must(t, os.RemoveAll(s.cacheDir))
			case "corrupt":
				writeFile(t, name, []byte("[broken"))
			case "outdated":
				ref, err := s.buildReference(sid)
				must(t, err)
				(*ref.Files)[0].Size = 99
				data, err := encode(ref)
				must(t, err)
				writeFile(t, name, data)
			}
			var out bytes.Buffer
			must(t, s.refresh(&out))
			if !strings.Contains(out.String(), "1 refreshed") {
				t.Fatal(out.String())
			}
			ref, ok := s.cachedReference(sid)
			if !ok || ref.Files == nil || (*ref.Files)[0].Size != 7 {
				t.Fatalf("bad cache: %+v", ref)
			}
			if !bytes.Equal(before, readFile(t, s.object(sid))) {
				t.Fatal("refresh modified storage object")
			}
			if _, err := os.Stat(filepath.Join(s.localRoot, "sessions")); !os.IsNotExist(err) {
				t.Fatal("storage owns a sessions directory")
			}
			out.Reset()
			must(t, s.refresh(&out))
			if !strings.Contains(out.String(), "0 refreshed, 1 unchanged") {
				t.Fatal(out.String())
			}
		})
	}
}
func TestRefreshPrunesOnlyDeletedSessionCaches(t *testing.T) {
	s, sid, _, _ := verifyFixture(t)
	other := filepath.Join(s.cacheDir, "keep.txt")
	writeFile(t, other, []byte("keep"))
	must(t, os.Remove(s.object(sid)))
	refs, err := s.sessionReferences()
	must(t, err)
	if len(refs) != 0 {
		t.Fatal("cached deleted session listed")
	}
	must(t, s.refresh(io.Discard))
	if _, err := os.Stat(filepath.Join(s.cacheDir, sid+".yaml")); !os.IsNotExist(err) {
		t.Fatal("stale cache retained")
	}
	if string(readFile(t, other)) != "keep" {
		t.Fatal("unrelated file removed")
	}
}
func TestRefreshContinuesAndPreservesNewerCache(t *testing.T) {
	s, sid, _, _ := verifyFixture(t)
	ref, err := s.buildReference(sid)
	must(t, err)
	ref.Format = referenceFormat + 1
	data, err := encode(ref)
	must(t, err)
	name := filepath.Join(s.cacheDir, sid+".yaml")
	writeFile(t, name, data)
	if err = s.refresh(io.Discard); err == nil {
		t.Fatal("newer cache format overwritten")
	}
	if !bytes.Equal(data, readFile(t, name)) {
		t.Fatal("newer cache changed")
	}
}
func TestCacheIsPartitionedByEndpoint(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	if cacheDirectory(config, "https://example.test/one") == cacheDirectory(config, "https://example.test/two") {
		t.Fatal("endpoint caches overlap")
	}
}

func TestBackupExcludesAgentState(t *testing.T) {
	source := t.TempDir()
	s := newStore(t, filepath.Join(t.TempDir(), "store"))
	s.cacheDir = cacheDirectory(filepath.Join(source, "config"), s.localRoot)
	s.logRoot = filepath.Join(source, "agent-logs")
	writeFile(t, filepath.Join(s.cacheDir, "cache.yaml"), []byte("cache"))
	writeFile(t, filepath.Join(s.logRoot, "active.log"), []byte("log"))
	writeFile(t, filepath.Join(source, "file"), []byte("keep"))
	id, err := s.backup(source)
	must(t, err)
	_, files, err := s.sessionFiles(id)
	must(t, err)
	if len(files) != 1 || files[0].relative != "file" {
		t.Fatal("agent state was backed up", files)
	}
}

type publishAfterSessionInventory struct {
	http.RoundTripper
	publish func()
}

func (p publishAfterSessionInventory) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := p.RoundTripper.RoundTrip(req)
	if err == nil && req.URL.Path == "/sessions" {
		p.publish()
	}
	return response, err
}

func TestRefreshPreservesCachePublishedAfterStorageInventory(t *testing.T) {
	s, initialID, _, _ := verifyFixture(t)
	stale := strings.Repeat("0", 64) + "S"
	stalePath := filepath.Join(s.cacheDir, stale+".yaml")
	writeFile(t, stalePath, []byte("obsolete cache entry"))
	var session Session
	must(t, s.read(initialID, 'S', &session))
	session.Comment = "Another backup published during refresh"
	data, err := encode(session)
	must(t, err)
	newID := hash(data) + "S"
	published := false
	transport := s.client.HTTP.Transport
	s.client.HTTP.Transport = publishAfterSessionInventory{transport, func() {
		if published {
			return
		}
		published = true
		must(t, s.put(newID, data))
		s.cacheSession(newID)
		if _, ok := s.cachedReference(newID); !ok {
			t.Fatal("fixture could not publish the new cache")
		}
	}}
	defer func() { s.client.HTTP.Transport = transport }()

	must(t, s.refresh(io.Discard))
	if !published {
		t.Fatal("fixture did not publish the session during refresh")
	}
	if _, ok := s.cachedReference(newID); !ok {
		t.Fatal("refresh removed a newly published reference")
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatal("refresh missed the already stale reference")
	}
}
