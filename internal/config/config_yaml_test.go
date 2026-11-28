package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func TestLoadRejectsTrailingYAMLDocuments(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "config.yaml")
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	requireSingleDocument := func(label string) {
		t.Helper()
		_, err := LoadAt(name, dir)
		if err == nil || !strings.Contains(err.Error(), label) || !strings.Contains(err.Error(), "single YAML document") {
			t.Fatalf("expected %s to reject extra documents, got %v", label, err)
		}
	}
	write("directories: [first]\n---\ndirectories: [second]\n")
	requireSingleDocument(name)
	write("directories: []\n---\n") // An empty second document is still a document.
	requireSingleDocument(name)
	write("directories: []\n")

	for _, tc := range []struct{ name, value string }{
		{"HOBALIGHT_DIRECTORIES", "[first]\n---\n[second]\n"},
		{"HOBALIGHT_EXCLUDE", "[first]\n---\n[second]\n"},
		{"HOBALIGHT_RETENTION", "{days: 12}\n---\n{days: 3}\n"},
		{"HOBALIGHT_CHUNKING", "{mode: fixed}\n---\n{mode: cdc}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			requireSingleDocument(tc.name)
		})
	}
}

func TestLoadSingleYAMLDocumentPreservesEmptyAndNullValues(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "config.yaml")
	load := func(contents string) Config {
		t.Helper()
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadAt(name, dir)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, contents := range []string{"", "# comment only\n", "null\n"} {
		c := load(contents)
		if c.Workers != DefaultWorkers || c.TrashRetentionDays != DefaultTrashRetentionDays || c.Chunking.Mode != "whole" || c.Storage != dir {
			t.Fatalf("defaults changed for %q: %+v", contents, c)
		}
	}

	const configured = "directories: [first]\nexclude: ['*.bak']\nretention: {days: 2}\nchunking: {mode: fixed}\n...\n# trailing comment\n"
	t.Setenv("HOBALIGHT_DIRECTORIES", "")
	t.Setenv("HOBALIGHT_EXCLUDE", "")
	t.Setenv("HOBALIGHT_RETENTION", "null")
	t.Setenv("HOBALIGHT_CHUNKING", "null")
	c := load(configured)
	if len(c.Directories) != 1 || c.Directories[0].Path != filepath.Join(dir, "first") || len(c.Exclude) != 1 || c.Exclude[0] != "*.bak" || c.Retention != (model.Retention{}) || c.Chunking.Mode != "whole" {
		t.Fatalf("empty and null overrides changed: %+v", c)
	}

	t.Setenv("HOBALIGHT_DIRECTORIES", "null")
	t.Setenv("HOBALIGHT_EXCLUDE", "null")
	c = load(configured)
	if len(c.Directories) != 0 || len(c.Exclude) != 0 {
		t.Fatalf("null list overrides should clear the lists: %+v", c)
	}
}
