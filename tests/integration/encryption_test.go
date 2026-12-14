package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"gopkg.in/yaml.v3"
)

func TestIntegrationEncryptionAndPlaintextReuse(t *testing.T) {
	c := newCLI(t)
	c.timeout = time.Minute
	writeFile(t, filepath.Join(c.source, "old.txt"), []byte("old plaintext"))
	c.ok("backup", c.source)
	old := c.ids('S')[0]
	originalF := c.ids('F')[0]
	originalB := c.ids('B')[0]
	oldF := readFile(t, c.object(originalF))
	oldB := readFile(t, c.object(originalB))
	env := map[string]string{"HOBALIGHT_PASSWORD": "correct horse battery"}
	profile, err := objectcrypto.NewProfile(env["HOBALIGHT_PASSWORD"])
	must(t, err)
	configName := filepath.Join(c.storage, "encrypted.conf")
	yamlFile(t, configName, Config{Encryption: &profile, Workers: 2})
	var saved struct {
		Encryption map[string]string `yaml:"encryption"`
	}
	decodeFile(t, configName, &saved)
	if len(saved.Encryption) != 1 || !strings.HasPrefix(saved.Encryption["fingerprint"], "v2:") {
		t.Fatal("expected a single versioned fingerprint in the configuration")
	}
	env["HOBALIGHT_CONFIG"] = configName
	run := func(args ...string) string {
		t.Helper()
		out, e := c.command(env, args...)
		if e != nil {
			t.Fatalf("%v: %v\n%s", args, e, out)
		}
		return out
	}
	writeFile(t, filepath.Join(c.source, "new.txt"), bytes.Repeat([]byte("encrypted content\n"), 10000))
	env["HOBALIGHT_PASSWORD_1"] = "different-read-password"
	run("backup", c.source)
	index := readFile(t, filepath.Join(c.cacheDir(), "index.sqlite"))
	if !bytes.Contains(index, []byte("new.txt")) || bytes.Contains(index, []byte("encrypted content")) || bytes.Contains(index, []byte(env["HOBALIGHT_PASSWORD"])) {
		t.Fatal("expected only metadata for encrypted files in cache")
	}
	delete(env, "HOBALIGHT_PASSWORD_1")
	if !bytes.Equal(oldF, readFile(t, c.object(originalF))) || !bytes.Equal(oldB, readFile(t, c.object(originalB))) {
		t.Fatal("legacy objects rewritten")
	}
	var encryptedSession string
	for _, id := range c.ids('S') {
		if id != old {
			encryptedSession = id
		}
	}
	if string(readFile(t, c.object(encryptedSession))[:4]) != "HES2" {
		t.Fatal("missing envelope")
	}
	for _, kind := range []byte{'F', 'B'} {
		for _, id := range c.ids(kind) {
			if id != originalF && id != originalB {
				if string(readFile(t, c.object(id))[:4]) != "HE"+string(kind)+"2" {
					t.Fatal("new object not encrypted", id)
				}
			}
		}
	}
	run("verify", encryptedSession)
	// Wrong active password fails before creating any new object/session.
	before := strings.Join(append(append(c.ids('S'), c.ids('F')...), c.ids('B')...), ",")
	if out, e := c.command(map[string]string{"HOBALIGHT_CONFIG": configName}, "backup", c.source); e == nil || !strings.Contains(out, "requires a terminal") {
		t.Fatal(e, out)
	}
	bad := map[string]string{"HOBALIGHT_CONFIG": configName, "HOBALIGHT_PASSWORD": "wrong"}
	if out, e := c.command(bad, "backup", c.source); e == nil || !strings.Contains(out, "active encryption key") {
		t.Fatal(e, out)
	}
	after := strings.Join(append(append(c.ids('S'), c.ids('F')...), c.ids('B')...), ",")
	if before != after {
		t.Fatal("wrong password wrote objects")
	}
	// An empty config plus password is sufficient for restore and maintenance.
	must(t, os.Remove(configName))
	delete(env, "HOBALIGHT_CONFIG")
	env["HOBALIGHT_PASSWORD_1"] = env["HOBALIGHT_PASSWORD"]
	env["HOBALIGHT_PASSWORD"] = "wrong-shadowed-primary"
	env["HOBALIGHT_PASSWORD_3"] = "another-password"
	dest := filepath.Join(c.root, "recovered")
	run("restore-to", encryptedSession, ".", dest)
	for _, name := range []string{"old.txt", "new.txt"} {
		if !bytes.Equal(readFile(t, filepath.Join(c.source, name)), readFile(t, filepath.Join(dest, name))) {
			t.Fatal("restore differs")
		}
	}
	run("verify", encryptedSession)
	run("view", encryptedSession, "new.txt")
	run("diff", old, encryptedSession)
	// No secret: old snapshot remains usable, encrypted one is incomplete, not OK.
	out, e := c.command(nil, "verify", encryptedSession)
	if e == nil || !strings.Contains(out, "UNVERIFIED") {
		t.Fatal(e, out)
	}
	c.ok("verify", old)
	c.ok("restore-to", old, ".", filepath.Join(c.root, "legacy"))
	if out, e = c.command(nil, "gc"); e == nil || !strings.Contains(out, "aborted before moving") {
		t.Fatal(e, out)
	}
}

func TestIntegrationPerSourceEncryption(t *testing.T) {
	c := newCLI(t)
	// Trying several passwords against two profiles can exceed 20s on Intel macOS runners.
	c.timeout = time.Minute
	pa, e := objectcrypto.NewProfile("source-a")
	must(t, e)
	pb, e := objectcrypto.NewProfile("source-b")
	must(t, e)
	roots := []string{filepath.Join(c.root, "plain"), filepath.Join(c.root, "secret-a"), filepath.Join(c.root, "secret-b")}
	for _, root := range roots {
		writeFile(t, filepath.Join(root, "file"), []byte(root))
	}
	configuration := Config{Directories: []Source{{Path: roots[0]}, {Path: roots[1], Encryption: &pa}, {Path: roots[2], Encryption: &pb}}}
	path := filepath.Join(c.storage, "sources.conf")
	yamlFile(t, path, configuration)
	env := map[string]string{"HOBALIGHT_CONFIG": path, "HOBALIGHT_PASSWORD": "source-b", "HOBALIGHT_PASSWORD_1": "unrelated", "HOBALIGHT_PASSWORD_7": "source-a"}
	run := func(args ...string) string {
		t.Helper()
		out, e := c.command(env, args...)
		if e != nil {
			t.Fatalf("%v: %v\n%s", args, e, out)
		}
		return out
	}
	missing := map[string]string{"HOBALIGHT_CONFIG": path, "HOBALIGHT_PASSWORD": "source-a"}
	if out, e := c.command(missing, "backup"); e == nil || !strings.Contains(out, "requires a terminal") {
		t.Fatal(e, out)
	}
	if len(c.ids('S'))+len(c.ids('F'))+len(c.ids('B')) != 0 {
		t.Fatal("missing source key wrote objects")
	}
	run("backup")
	sid := c.ids('S')[0]
	raw := readFile(t, c.object(sid))
	if bytes.HasPrefix(raw, []byte("HE")) {
		t.Fatal("source profile encrypted S")
	}
	var session Session
	must(t, yaml.Unmarshal(raw, &session))
	if len(session.Sources) != 3 || len(session.Files) != 3 {
		t.Fatal(session)
	}
	var plainFiles, encryptedFiles int
	for _, fid := range session.Files {
		b := readFile(t, c.object(fid))
		if bytes.HasPrefix(b, []byte("HEF2")) {
			encryptedFiles++
		} else {
			plainFiles++
		}
	}
	if plainFiles != 1 || encryptedFiles != 2 {
		t.Fatal(plainFiles, encryptedFiles)
	}
	run("verify", sid)
	// With no original profiles, all supplied passwords still find their own objects.
	must(t, os.Remove(path))
	delete(env, "HOBALIGHT_CONFIG")
	dest := filepath.Join(c.root, "restore")
	run("restore-to", sid, ".", dest)
	for _, root := range roots {
		rel, e := session.SessionPath(filepath.ToSlash(filepath.Join(root, "file")))
		must(t, e)
		if string(readFile(t, filepath.Join(dest, filepath.FromSlash(rel)))) != root {
			t.Fatal("wrong restored content")
		}
	}
	// No secrets: plain independent files survive and verify reports an incomplete check.
	out, e := c.command(nil, "verify", sid)
	if e == nil || !strings.Contains(out, "UNVERIFIED") {
		t.Fatal(e, out)
	}
	dest = filepath.Join(c.root, "partial")
	out, e = c.command(nil, "restore-to", sid, ".", dest)
	if e == nil {
		t.Fatal("missing key restore succeeded", out)
	}
	rel, e := session.SessionPath(filepath.ToSlash(filepath.Join(roots[0], "file")))
	must(t, e)
	if string(readFile(t, filepath.Join(dest, filepath.FromSlash(rel)))) != roots[0] {
		t.Fatal("plain file not recovered")
	}
}

func TestBrowseKeepsReadableSessionsWhenKeyIsUnavailable(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "plain.txt"), []byte("readable"))
	c.ok("backup", c.source)
	plain := c.ids('S')[0]

	password := "browser fixture password"
	profile, err := objectcrypto.NewProfile(password)
	must(t, err)
	encryptedConfig := filepath.Join(c.storage, "encrypted.yaml")
	yamlFile(t, encryptedConfig, Config{Encryption: &profile})
	writeFile(t, filepath.Join(c.source, "encrypted.txt"), []byte("requires a key"))
	out, err := c.command(map[string]string{"HOBALIGHT_PASSWORD": password}, "--config", encryptedConfig, "backup", c.source)
	if err != nil {
		t.Fatalf("encrypted backup: %v\n%s", err, out)
	}

	// Clear the local index so both session headers come from storage.
	readConfig := filepath.Join(c.storage, "agent.yaml")
	must(t, os.RemoveAll(c.cacheDir()))
	yamlFile(t, readConfig, Config{})
	out, err = c.commandInput(nil, "\n\n\nrq", "--config", readConfig, "browse")
	if err != nil || !strings.Contains(out, "Skipped sessions: 1") || !strings.Contains(out, plain[:8]) {
		t.Fatalf("browse hid the readable session: %v\n%s", err, out)
	}
	if !strings.Contains(out, "r Restore") || !strings.Contains(out, "q Quit") || !strings.Contains(out, "Restored ") {
		t.Fatalf("browse did not restore the selected plaintext file: %s", out)
	}
}
