package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupSummaryCLI(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "a"), []byte("alpha"))
	out := c.ok("backup", c.source)
	requireOutput(t, out, "Files: 1 processed, 1 new, 0 errors", "added [", "Backup finished:")
	out = c.ok("backup", c.source)
	requireOutput(t, out, "Files: 1 processed, 0 new, 0 errors", "0 B added")
	writeFile(t, filepath.Join(c.source, "b"), []byte("alpha"))
	writeFile(t, filepath.Join(c.source, "a"), []byte("changed alpha"))
	out = c.ok("backup", c.source)
	requireOutput(t, out, "Files: 2 processed, 2 new, 0 errors", "added [")
	out = c.ok("backup", c.source)
	requireOutput(t, out, "Files: 2 processed, 0 new, 0 errors", "0 B added")
	if strings.Contains(out, "Blob") || strings.Contains(out, "Saved file data") {
		t.Fatal(out)
	}
}
func TestBackupSummaryMultipleDirectoriesAndErrors(t *testing.T) {
	c := newCLI(t)
	other := filepath.Join(c.root, "other")
	writeFile(t, filepath.Join(other, "file"), []byte("x"))
	config := filepath.Join(c.root, "multi.conf")
	yamlFile(t, config, Config{Storage: c.storage, Directories: []Source{{Path: c.source}, {Path: other}}})
	out := c.ok("--config", config, "backup")
	requireOutput(t, out, "Files: 0 processed, 0 new, 0 errors", "Files: 1 processed, 1 new, 0 errors")
	if strings.Count(out, "Backup finished:") != 2 {
		t.Fatal(out)
	}
	bad, _, _, _, obstruction := failedSnapshot(t)
	out, err := bad.command(nil, "backup", bad.source)
	if err == nil {
		t.Fatal("failed backup passed")
	}
	requireOutput(t, out, "1 error", "Backup failed:")
	must(t, os.RemoveAll(obstruction))
}
