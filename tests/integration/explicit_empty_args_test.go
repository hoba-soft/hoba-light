package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageRejectsExplicitEmptyConfig(t *testing.T) {
	c := newCLI(t)
	config := filepath.Join(c.root, "selected storage.yaml")
	yamlFile(t, config, Config{Storage: c.storage})

	for _, args := range [][]string{
		{"--config", "", "gc", "--dry-run"},
		{"--config=", "gc", "--dry-run"},
	} {
		c.fails("config path must not be empty", args...)
		out, err := c.command(map[string]string{"HOBALIGHT_CONFIG": config}, args...)
		if err == nil || !strings.Contains(out, "config path must not be empty") {
			t.Fatalf("explicit empty flag did not override environment configuration: %v\n%s", err, out)
		}
	}

	c.ok("gc", "--dry-run")
	c.ok("--config", config, "gc", "--dry-run")
	out, err := c.command(map[string]string{"HOBALIGHT_CONFIG": ""}, "gc", "--dry-run")
	if err != nil {
		t.Fatalf("empty environment configuration should use the default: %v\n%s", err, out)
	}
}

func TestBackupRejectsExplicitEmptySource(t *testing.T) {
	c := newCLI(t)
	config := filepath.Join(c.root, "sources.yaml")
	yamlFile(t, config, Config{Directories: []Source{{Path: c.source}}})
	writeFile(t, filepath.Join(c.source, "configured.txt"), []byte("configured source"))
	writeFile(t, filepath.Join(c.root, "working.txt"), []byte("working directory"))

	c.fails("backup source must not be empty", "--config", config, "backup", "")
	c.fails("backup source must not be empty", "--config", config, "backup", "--", "")
	if sessions := c.refs(); len(sessions) != 0 {
		t.Fatalf("empty source created a session: %v", sessions)
	}

	c.ok("--config", config, "backup")
	sessions := c.refs()
	if len(sessions) != 1 || sessions[0].Directory != filepath.ToSlash(c.source) {
		t.Fatalf("backup without an operand did not use the configured source: %v", sessions)
	}

	c.ok("--config", config, "backup", ".")
	sessions = c.refs()
	if len(sessions) != 2 {
		t.Fatalf("explicit dot did not create another session: %v", sessions)
	}
	want, err := filepath.EvalSymlinks(c.root)
	must(t, err)
	last := latestRef(sessions)
	got, err := filepath.EvalSymlinks(filepath.FromSlash(last.Directory))
	must(t, err)
	if got != want {
		t.Fatalf("explicit dot selected directory %q, want %q", got, want)
	}
}
