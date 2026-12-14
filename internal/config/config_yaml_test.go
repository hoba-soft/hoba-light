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
		if c.Workers != DefaultWorkers || c.Retention.TrashDays != DefaultTrashRetentionDays || c.Chunking.Mode != "whole" || c.Endpoint() != dir {
			t.Fatalf("defaults changed for %q: %+v", contents, c)
		}
	}

	const configured = "directories: [first]\nexclude: ['*.bak']\nretention: {days: 2}\nchunking: {mode: fixed}\n...\n# trailing comment\n"
	t.Setenv("HOBALIGHT_DIRECTORIES", "")
	t.Setenv("HOBALIGHT_EXCLUDE", "")
	t.Setenv("HOBALIGHT_RETENTION", "null")
	t.Setenv("HOBALIGHT_CHUNKING", "null")
	c := load(configured)
	if len(c.Directories) != 1 || c.Directories[0].Path != filepath.Join(dir, "first") || len(c.Exclude) != 1 || c.Exclude[0] != "*.bak" || c.Retention != (model.Retention{TrashDays: DefaultTrashRetentionDays}) || c.Chunking.Mode != "whole" {
		t.Fatalf("empty and null overrides changed: %+v", c)
	}

	t.Setenv("HOBALIGHT_DIRECTORIES", "null")
	t.Setenv("HOBALIGHT_EXCLUDE", "null")
	c = load(configured)
	if len(c.Directories) != 0 || len(c.Exclude) != 0 {
		t.Fatalf("null list overrides should clear the lists: %+v", c)
	}
}

func TestTrashRetentionSettings(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "hobalight.conf")
	for _, tt := range []struct {
		settings string
		want     int
	}{
		{"retention: {days: 7}", 30},
		{"retention: {trash_days: 17}", 17},
		{"trash_retention_days: 1.5", 0},
		{"trash_retention_days: 2.0", 0},
		{"trash_retention_days: null", 0},
		{"trash_retention_days: 12\nretention: {sessions: 2}", 12},
		{"store_format: 1\nstorage: .", 30},
		{"retention: {trash_days: 0}", 0},
		{"retention: {trash_days: 365001}", 0},
		{"retention: {trash_days: 4, trash_days: 5}", 0},
		{"trash_retention_days: 3\nretention: {trash_days: 4}", 0},
	} {
		if err := os.WriteFile(name, []byte(tt.settings), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadAt(name, dir)
		if tt.want == 0 {
			if err == nil {
				t.Errorf("accepted %q", tt.settings)
			}
			continue
		}
		if err != nil || c.Retention.TrashDays != tt.want {
			t.Errorf("%q: got %+v, %v", tt.settings, c.Retention, err)
		}
	}
	if err := os.WriteFile(name, []byte("retention: {trash_days: 42}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOBALIGHT_RETENTION", "{days: 8}")
	c, err := LoadAt(name, dir)
	if err != nil || c.Retention.TrashDays != 42 || c.Retention.Days != 8 {
		t.Fatal(c.Retention, err)
	}
	t.Setenv("HOBALIGHT_RETENTION", "{trash_days: 7}")
	c, err = LoadAt(name, dir)
	if err != nil || c.Retention.TrashDays != 7 || c.Retention.Enabled() {
		t.Fatal(c.Retention, err)
	}
}
