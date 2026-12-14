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
			switch kind {
			case "missing":
				must(t, os.RemoveAll(s.cacheDir))
			case "corrupt":
				cacheExec(t, s, "UPDATE sessions SET header='broken'")
			case "outdated":
				cacheExec(t, s, "UPDATE objects SET size=99")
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
	if _, ok := s.cachedReference(sid); ok {
		t.Fatal("stale cache retained")
	}
	if string(readFile(t, other)) != "keep" {
		t.Fatal("unrelated file removed")
	}
}
func TestRefreshContinuesAndPreservesNewerCache(t *testing.T) {
	s, sid, _, _ := verifyFixture(t)
	cacheExec(t, s, "PRAGMA user_version=99")
	name := filepath.Join(s.cacheDir, "index.sqlite")
	before := readFile(t, name)
	if err := s.refresh(io.Discard); err == nil {
		t.Fatal("newer cache overwritten", sid)
	}
	if !bytes.Equal(before, readFile(t, name)) {
		t.Fatal("newer cache changed")
	}
}
func cacheExec(t *testing.T, s *Agent, q string, args ...any) {
	t.Helper()
	db, err := s.openIndex()
	must(t, err)
	defer db.Close()
	_, err = db.Exec(q, args...)
	must(t, err)
}
func TestCacheBesideConfig(t *testing.T) {
	root := t.TempDir()
	if cacheDirectory(filepath.Join(root, "custom.conf")) != filepath.Join(root, "sessions") {
		t.Fatal("wrong cache directory")
	}
}

func TestBackupExcludesAgentState(t *testing.T) {
	source := t.TempDir()
	s := newStore(t, filepath.Join(t.TempDir(), "store"))
	s.cacheDir = cacheDirectory(filepath.Join(source, "config"))
	s.logRoot = filepath.Join(source, "logs")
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
	cacheExec(t, s, "INSERT INTO sessions(hash,header) SELECT ?,header FROM sessions LIMIT 1", stale)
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
		s.cacheSession(newID, session)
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
	if _, _, ok := s.browseSessionHeader(stale); ok {
		t.Fatal("refresh missed the already stale reference")
	}
}

func TestSharedIndexAndObjectReads(t *testing.T) {
	s := newStore(t, t.TempDir())
	source := t.TempDir()
	writeFile(t, filepath.Join(source, "dir", "file"), []byte("content"))
	first, err := s.backup(source)
	must(t, err)
	second, err := s.backup(source)
	must(t, err)
	if first == second {
		t.Fatal("expected distinct snapshots")
	}
	db, err := s.openIndex()
	must(t, err)
	for table, want := range map[string]int{"objects": 1, "paths": 2, "sessions": 2, "entries": 4} {
		var n int
		must(t, db.QueryRow("SELECT count(*) FROM "+table).Scan(&n))
		if n != want {
			t.Fatalf("%s: got %d want %d", table, n, want)
		}
	}
	var hash string
	must(t, db.QueryRow("SELECT hash FROM objects").Scan(&hash))
	must(t, db.Close())
	must(t, s.pruneIndex([]string{first}))
	if _, ok := s.cachedReference(second); !ok {
		t.Fatal("lost shared entries")
	}
	must(t, os.RemoveAll(s.cacheDir))
	var f File
	must(t, s.read(hash, 'F', &f))
	s.flushFiles()
	db, err = s.openIndex()
	must(t, err)
	defer db.Close()
	var original string
	must(t, db.QueryRow("SELECT original FROM objects WHERE hash=?", hash).Scan(&original))
	if original != f.Path {
		t.Fatal(original)
	}
}
