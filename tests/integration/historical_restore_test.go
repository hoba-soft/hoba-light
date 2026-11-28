package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRepositoryFromV110(t *testing.T) {
	c := newCLI(t)
	must(t, os.RemoveAll(c.storage))
	fixture := filepath.Join("testdata", "hobalight-v1.1.0", "repository")
	must(t, os.CopyFS(c.storage, os.DirFS(fixture)))

	sessions := c.ids('S')
	if len(sessions) != 1 {
		t.Fatalf("expected one historical session: %v", sessions)
	}
	session := sessions[0]
	expected := map[string][]byte{"example.txt": []byte("Hoba Light historical compatibility fixture\n")}
	oldRestore := filepath.Join(c.root, "restore-old")
	c.ok("restore-to", session, ".", oldRestore)
	assertTree(t, oldRestore, expected)

	writeFile(t, filepath.Join(c.source, "example.txt"), []byte("new copy from current version\n"))
	c.ok("backup", c.source)
	sessions = c.ids('S')
	if len(sessions) != 2 {
		t.Fatalf("new backup failed to keep two sessions: %v", sessions)
	}
	current := sessions[0]
	if current == session {
		current = sessions[1]
	} else if sessions[1] != session {
		t.Fatal("historical session was replaced")
	}
	newRestore := filepath.Join(c.root, "restore-new")
	c.ok("restore-to", current, ".", newRestore)
	if !bytes.Equal(readFile(t, filepath.Join(newRestore, "example.txt")), readFile(t, filepath.Join(c.source, "example.txt"))) {
		t.Fatal("new session restored different bytes")
	}
	oldAfter := filepath.Join(c.root, "restore-old-after")
	c.ok("restore-to", session, ".", oldAfter)
	assertTree(t, oldAfter, expected)
}
