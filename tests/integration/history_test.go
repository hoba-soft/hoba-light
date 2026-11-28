package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func historyFixture(t *testing.T) (*cliTest, string, string, string) {
	t.Helper()
	c := newCLI(t)
	target := filepath.Join(c.source, "target.txt")
	writeFile(t, target, []byte("old version"))
	writeFile(t, filepath.Join(c.source, "other", "target.txt"), []byte("different file"))
	c.ok("backup", c.source)
	oldest := latestRef(c.refs()).Session
	c.ok("backup", c.source)
	writeFile(t, target, []byte("new version with different size"))
	c.ok("backup", c.source)
	newest := latestRef(c.refs()).Session
	return c, target, oldest, newest
}

func TestHistoryCommand(t *testing.T) {
	c, target, oldest, newest := historyFixture(t)
	oldFile := fileIDAt(t, c, oldest, "/source/target.txt")
	newFile := fileIDAt(t, c, newest, "/source/target.txt")
	other := fileIDAt(t, c, oldest, "/other/target.txt")
	for _, args := range [][]string{{"history", target}, {"history", oldest[:8], "target.txt"}, {"history", newest, "target.txt"}} {
		out := c.ok(args...)
		requireOutput(t, out, "History:", oldFile[:8], newFile[:8], "2 sessions", "1 session", "11 B")
		if strings.Count(out, oldFile[:8]) != 1 || strings.Contains(out, other[:8]) {
			t.Fatal("versions not grouped or path match not exact:", out)
		}
		if strings.Index(out, newFile[:8]) > strings.Index(out, oldFile[:8]) {
			t.Fatal("wrong version ordering:", out)
		}
	}
	c.fails("usage: history", "history")
	c.fails("absolute source path", "history", "target.txt")
	c.fails("file not found", "history", oldest, "other")
	c.fails("file not found", "history", oldest, "absent.txt")
	c.fails("relative", "history", oldest, "../target.txt")
	requireOutput(t, c.ok("history", filepath.Join(c.source, "absent.txt")), "No file versions found")
	must(t, os.RemoveAll(c.cacheDir()))
	requireOutput(t, c.ok("history", target), "2 sessions", newFile[:8], oldFile[:8])
	c.ok("refresh")
	c.ok("delete", "--force", oldFile)
	out := c.ok("history", target)
	if strings.Contains(out, oldFile[:8]) {
		t.Fatal("history includes archived versions:", out)
	}
	requireOutput(t, out, newFile[:8])
}

func TestHistoryIncludesFailedVersion(t *testing.T) {
	c, _, failed, fid, obstruction := failedSnapshot(t)
	must(t, os.RemoveAll(obstruction))
	out := c.ok("history", failed, "nested/bad.txt")
	requireOutput(t, out, "[error] "+fid[:8], "11 B")

}
