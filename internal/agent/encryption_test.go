package agent

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func encryptionRing(t *testing.T, password string, others ...string) *objectcrypto.Ring {
	t.Helper()
	p, e := objectcrypto.NewProfile(password)
	must(t, e)
	r, e := objectcrypto.New(append([]string{password}, others...), nil, &p)
	must(t, e)
	return r
}
func TestEncryptedBackupMixedKeysPartialRestore(t *testing.T) {
	root := t.TempDir()
	a := newStore(t, filepath.Join(root, "store"))
	src := filepath.Join(root, "source")
	writeFile(t, filepath.Join(src, "plain"), []byte("legacy bytes"))
	_, err := a.backup(src)
	must(t, err)
	plainIDs, err := a.client.Sessions()
	must(t, err)
	a.crypto = encryptionRing(t, "key-A")
	writeFile(t, filepath.Join(src, "a"), []byte("A shared"))
	writeFile(t, filepath.Join(src, "a-copy"), []byte("A shared"))
	sidA, err := a.backup(src)
	must(t, err)
	a.crypto = encryptionRing(t, "key-B", "key-A")
	writeFile(t, filepath.Join(src, "b"), bytes.Repeat([]byte("B data"), 10000))
	sid, err := a.backup(src)
	must(t, err)
	if string(readFile(t, a.object(sid))[:4]) != "HES2" {
		t.Fatal("session not encrypted")
	}
	var session Session
	must(t, a.read(sid, 'S', &session))
	var sharedBlob string
	original := map[string][]byte{}
	for _, fid := range session.Files {
		var f File
		must(t, a.read(fid, 'F', &f))
		raw := readFile(t, a.object(fid))
		original[fid] = raw
		if filepath.Base(f.Path) == "plain" {
			if bytes.HasPrefix(raw, []byte("HE")) {
				t.Fatal("legacy rewritten")
			}
		}
		if filepath.Base(f.Path) == "a" {
			sharedBlob = f.ContentChunks()[0].Blob
		}
	}
	// Repeating the backup must not rewrite metadata with a fresh nonce.
	_, err = a.backup(src)
	must(t, err)
	for id, old := range original {
		if !bytes.Equal(old, readFile(t, a.object(id))) {
			t.Fatal("reused metadata changed")
		}
	}
	service, _ := fixtureServices.Load(a)
	service.(*fixtureService).owner.SetEncryption(a.crypto)
	var report bytes.Buffer
	must(t, a.verify([]string{sid}, &report))
	// Old plain snapshots remain independently restorable.
	must(t, a.restoreTo(plainIDs[0], filepath.Join(root, "old"), "", io.Discard))
	must(t, a.restoreTo(sidA, filepath.Join(root, "A"), "", io.Discard))
	must(t, a.restoreTo(sid, filepath.Join(root, "all"), "", io.Discard))
	if !bytes.Equal(readFile(t, filepath.Join(root, "all", "b")), readFile(t, filepath.Join(src, "b"))) {
		t.Fatal("restore changed bytes")
	}
	// Missing A does not prevent B or plain recovery; the final result is partial.
	reader, e := objectcrypto.New([]string{"key-B"}, nil, nil)
	must(t, e)
	a.crypto = reader
	service.(*fixtureService).owner.SetEncryption(reader)
	report.Reset()
	if a.verify([]string{sid, "--repair"}, &report) == nil || !strings.Contains(report.String(), "UNVERIFIED") {
		t.Fatal(report.String())
	}
	if err = a.gc(io.Discard); err == nil {
		t.Fatal("GC accepted unreadable graph")
	}
	dest := filepath.Join(root, "partial")
	if err = a.restoreTo(sid, dest, "", io.Discard); err == nil {
		t.Fatal("partial restore reported success")
	}
	if _, err = os.Stat(filepath.Join(dest, "a")); !os.IsNotExist(err) {
		t.Fatal("unreadable file published")
	}
	if _, err = os.Stat(filepath.Join(dest, "b")); err != nil {
		t.Fatal("independent file not recovered", err)
	}
	// Corrupt a shared encrypted blob; all dependent files fail, independent ones survive.
	a.crypto, err = objectcrypto.New([]string{"key-A", "key-B"}, nil, nil)
	must(t, err)
	raw := readFile(t, a.object(sharedBlob))
	raw[len(raw)-1] ^= 1
	writeFile(t, a.object(sharedBlob), raw)
	service.(*fixtureService).owner.SetEncryption(a.crypto)
	report.Reset()
	if a.verify([]string{sid}, &report) == nil {
		t.Fatal("corruption accepted")
	}
	if strings.Count(report.String(), sharedBlob) < 2 {
		t.Fatal("shared failure not attributed", report.String())
	}
	dest = filepath.Join(root, "corrupt")
	if a.restoreTo(sid, dest, "", io.Discard) == nil {
		t.Fatal("corruption accepted")
	}
	for _, name := range []string{"a", "a-copy"} {
		if _, err = os.Stat(filepath.Join(dest, name)); !os.IsNotExist(err) {
			t.Fatal("partial file published")
		}
	}
	if _, err = os.Stat(filepath.Join(dest, "b")); err != nil {
		t.Fatal(err)
	}
}

func TestEncryptionPreservesAllObjectIDsAndLegacyF(t *testing.T) {
	a, sid, fid, bid := verifyFixture(t)
	// Replace the F with its supported historical full-YAML identity.
	var s Session
	must(t, a.read(sid, 'S', &s))
	data := readFile(t, a.object(fid))
	legacyID := hash(data) + "F"
	must(t, a.put(legacyID, data))
	s.Files = []string{legacyID}
	sessionBytes, err := encode(s)
	must(t, err)
	legacySession := hash(sessionBytes) + "S"
	must(t, a.put(legacySession, sessionBytes))
	ring := encryptionRing(t, "password")
	originals := map[string][]byte{}
	for _, id := range []string{sid, fid, bid, legacyID, legacySession} {
		b := readFile(t, a.object(id))
		originals[id] = b
		encrypted, e := ring.Encode(id, b)
		must(t, e)
		writeFile(t, a.object(id), encrypted)
	}
	a.crypto = ring
	must(t, a.restoreTo(legacySession, filepath.Join(t.TempDir(), "restored"), "", io.Discard))
	// Read a standalone F without needing a readable S or any configuration.
	_, err = a.restoreResolved(legacyID, "", filepath.Join(t.TempDir(), "file"), io.Discard)
	must(t, err)
	for id, expected := range originals {
		got, e := a.readObject(id)
		must(t, e)
		if !bytes.Equal(got, expected) {
			t.Fatal("plaintext changed", id)
		}
	}
}

func TestEncryptedLastChunkDoesNotPublishPartialFile(t *testing.T) {
	root := t.TempDir()
	a := newStore(t, filepath.Join(root, "store"))
	a.crypto = encryptionRing(t, "chunk-key")
	a.chunking = config.Chunking{Mode: "fixed", Size: 4}
	src := filepath.Join(root, "source")
	writeFile(t, filepath.Join(src, "chunked"), []byte("aaaabbbbcccc"))
	writeFile(t, filepath.Join(src, "independent"), []byte("safe"))
	sid, e := a.backup(src)
	must(t, e)
	var s Session
	must(t, a.read(sid, 'S', &s))
	var target File
	var fid string
	for _, id := range s.Files {
		var f File
		must(t, a.read(id, 'F', &f))
		if filepath.Base(f.Path) == "chunked" {
			target = f
			fid = id
		}
	}
	if len(target.Chunks) != 3 {
		t.Fatal(target)
	}
	last := target.Chunks[2].Blob
	data := readFile(t, a.object(last))
	data[len(data)-1] ^= 1
	writeFile(t, a.object(last), data)
	dest := filepath.Join(root, "restore")
	if a.restoreTo(sid, dest, "", io.Discard) == nil {
		t.Fatal("corruption accepted")
	}
	if _, e = os.Stat(filepath.Join(dest, "chunked")); !os.IsNotExist(e) {
		t.Fatal("partial file published")
	}
	if string(readFile(t, filepath.Join(dest, "independent"))) != "safe" {
		t.Fatal("independent file lost")
	}
	// A corrupt F is isolated, and a corrupt S does not authorize reconstruction.
	data = readFile(t, a.object(fid))
	data[len(data)-1] ^= 1
	writeFile(t, a.object(fid), data)
	if a.restoreTo(sid, filepath.Join(root, "bad-F"), "", io.Discard) == nil {
		t.Fatal("bad metadata accepted")
	}
	data = readFile(t, a.object(sid))
	data[len(data)-1] ^= 1
	writeFile(t, a.object(sid), data)
	if a.restoreTo(sid, filepath.Join(root, "bad-S"), "", io.Discard) == nil {
		t.Fatal("bad root accepted")
	}
}

func TestSourceEncryptionProfiles(t *testing.T) {
	pa, e := objectcrypto.NewProfile("alpha")
	must(t, e)
	pb, e := objectcrypto.NewProfile("beta")
	must(t, e)
	for _, tc := range []struct {
		name   string
		global *objectcrypto.Profile
		single bool
	}{
		{"selective", nil, false}, {"global", &pa, false}, {"single override", &pa, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			a := newStore(t, filepath.Join(root, "store"))
			a.crypto, e = objectcrypto.New([]string{"beta", "alpha"}, nil, tc.global)
			must(t, e)
			dirs := []config.Source{{Path: filepath.Join(root, "one")}, {Path: filepath.Join(root, "two"), Encryption: &pb}}
			if tc.single {
				dirs = dirs[1:]
			}
			for _, dir := range dirs {
				writeFile(t, filepath.Join(dir.Path, "file"), []byte(dir.Path))
			}
			saved, e := a.runBackup(dirs, "", "", io.Discard, io.Discard, nil)
			must(t, e)
			raw := readFile(t, a.object(saved.id))
			if bytes.HasPrefix(raw, []byte("HE")) != (tc.global != nil) {
				t.Fatal("session did not follow global profile")
			}
			for _, fid := range saved.session.Files {
				var f File
				must(t, a.read(fid, 'F', &f))
				expected := tc.global
				if filepath.Dir(f.Path) == filepath.Join(root, "two") {
					expected = &pb
				}
				for _, id := range []string{fid, f.ContentChunks()[0].Blob} {
					b := readFile(t, a.object(id))
					profile, err := objectcrypto.HeaderProfile(id, bytes.NewReader(b))
					must(t, err)
					if expected == nil && profile != nil {
						t.Fatal("unexpected encryption")
					}
					if expected != nil && (profile == nil || profile.Fingerprint != expected.Fingerprint) {
						t.Fatal("wrong source key", id)
					}
				}
			}
			must(t, a.restoreTo(saved.id, filepath.Join(root, "restore"), "", io.Discard))
		})
	}
}

func TestSourceKeysAreCheckedBeforeAnyBackupWrites(t *testing.T) {
	root := t.TempDir()
	a := newStore(t, filepath.Join(root, "store"))
	p, e := objectcrypto.NewProfile("missing")
	must(t, e)
	a.crypto, e = objectcrypto.New([]string{"unrelated"}, nil, nil)
	must(t, e)
	dirs := []config.Source{{Path: filepath.Join(root, "plain")}, {Path: filepath.Join(root, "secret"), Encryption: &p}}
	for _, dir := range dirs {
		writeFile(t, filepath.Join(dir.Path, "file"), []byte("data"))
	}
	if _, e = a.runBackup(dirs, "", "", io.Discard, io.Discard, nil); e == nil {
		t.Fatal("missing key accepted")
	}
	entries, e := filepath.Glob(filepath.Join(a.localRoot, "objects", "*", "*"))
	must(t, e)
	if len(entries) != 0 {
		t.Fatal("preflight wrote objects")
	}
}

func TestExplicitSourceEncryptionInheritanceAndOverlap(t *testing.T) {
	root := t.TempDir()
	a := newStore(t, filepath.Join(root, "store"))
	p, e := objectcrypto.NewProfile("nested")
	must(t, e)
	a.crypto, e = objectcrypto.New([]string{"nested"}, nil, nil)
	must(t, e)
	source := filepath.Join(root, "source")
	child := filepath.Join(source, "child")
	file := filepath.Join(child, "file")
	writeFile(t, file, []byte("secret"))
	dirs := []config.Source{{Path: source, Encryption: &p}}
	saved, e := a.runBackup(dirs, file, "", io.Discard, io.Discard, nil)
	must(t, e)
	if len(saved.session.Files) != 1 || !bytes.HasPrefix(readFile(t, a.object(saved.session.Files[0])), []byte("HEF2")) {
		t.Fatal("explicit file lost inherited encryption")
	}
	// Ambiguous overlap must not silently select a key based on source order.
	dirs = []config.Source{{Path: source}, {Path: child, Encryption: &p}}
	if _, e = a.runBackup(dirs, "", "", io.Discard, io.Discard, nil); e == nil {
		t.Fatal("conflicting overlap accepted")
	}
	if _, e = a.runBackup(dirs, source, "", io.Discard, io.Discard, nil); e == nil {
		t.Fatal("explicit parent ignored protected child")
	}
}
