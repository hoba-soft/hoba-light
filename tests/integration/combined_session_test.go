package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCombinedBackupSession(t *testing.T) {
	c := newCLI(t)
	nested := filepath.Join(c.source, "nested")
	other := filepath.Join(c.root, "other")
	writeFile(t, filepath.Join(c.source, "top"), []byte("top"))
	writeFile(t, filepath.Join(nested, "same"), []byte("old"))
	writeFile(t, filepath.Join(nested, "excluded"), []byte("nested"))
	writeFile(t, filepath.Join(other, "same"), []byte("other"))
	c.ok("backup", nested)
	legacy := latestRef(c.refs()).Session

	config := filepath.Join(c.storage, "combined.conf")
	yamlFile(t, config, Config{Directories: []Source{
		{Path: c.source, Exclude: []string{"/nested/excluded"}},
		{Path: nested},
		{Path: filepath.Join(other, "same")},
	}})
	writeFile(t, filepath.Join(nested, "same"), []byte("new revision"))
	c.ok("--config", config, "backup", "--comment", "combined run")
	refs := c.refs()
	if len(refs) != 2 || len(c.ids('S')) != 2 {
		t.Fatalf("expected one old and one new session, got %+v", refs)
	}
	latest := latestRef(refs).Session
	session := c.session(latest)
	if len(session.Sources) != 3 || len(session.Files) != 4 {
		t.Fatalf("overlap or exclusion produced the wrong session: %+v", session)
	}
	relative := combinedFilePath(t, nested, "same")
	requireOutput(t, c.ok("list", latest, relative), "same")
	if got := c.ok("view", latest, relative); !strings.Contains(got, "new revision") {
		t.Fatalf("unexpected file view: %s", got)
	}
	requireOutput(t, c.ok("history", latest, relative), legacy[:8], latest[:8])
	requireOutput(t, c.ok("diff", legacy, "same", latest, relative), "old", "new revision")
	c.ok("verify", latest)

	destination := filepath.Join(c.root, "combined-restore")
	c.ok("restore-to", latest, ".", destination)
	assertTree(t, destination, map[string][]byte{
		combinedFilePath(t, c.source, "top"):    []byte("top"),
		relative:                                []byte("new revision"),
		combinedFilePath(t, nested, "excluded"): []byte("nested"),
		combinedFilePath(t, other, "same"):      []byte("other"),
	})
	destination = filepath.Join(c.root, "legacy-restore")
	c.ok("restore-to", legacy, ".", destination)
	assertTree(t, destination, map[string][]byte{"same": []byte("old"), "excluded": []byte("nested")})

	out, err := c.commandInput(nil, "q", "browse")
	must(t, err)
	requireOutput(t, out, "Sessions", "combined run", latest[:8], legacy[:8])
	if strings.Index(out, latest[:8]) > strings.Index(out, legacy[:8]) || strings.Contains(out, relative) {
		t.Fatalf("wrong chronological opening screen: %s", out)
	}
	c.ok("delete", "--force", latest, relative)
	c.ok("gc")
	newest := latestRef(c.refs()).Session
	requireOutput(t, c.ok("history", filepath.Join(nested, "same")), legacy[:8])
	c.ok("verify", newest)
}
