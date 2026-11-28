package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChunkingConfig(t *testing.T) {
	for _, mode := range []string{"whole", "fixed", "cdc"} {
		c, err := (Chunking{Mode: mode}).Resolve()
		if err != nil {
			t.Fatal(err)
		}
		if c.Mode != mode {
			t.Fatal(c)
		}
	}
	for _, c := range []Chunking{{Mode: "unknown"}, {Mode: "fixed", Size: -1}, {Mode: "fixed", Size: 1 << 31}, {Mode: "whole", Size: 4}, {Mode: "fixed", Min: 2}, {Mode: "cdc", Average: 3}, {Mode: "cdc", Min: 8, Average: 4, Max: 16}, {Mode: "cdc", Min: 1, Average: 8, Max: 4}, {Mode: "cdc", Max: 1 << 31}} {
		if _, err := c.Resolve(); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "config")
	if err := os.WriteFile(name, []byte("chunking:\n  mode: fixed\n  size: 123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadAt(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Chunking.Size != 123 || c.Sources["chunking"] != "config" {
		t.Fatal(c)
	}
	t.Setenv("HOBALIGHT_CHUNKING", "{mode: cdc, min: 64, average: 128, max: 512}")
	c, err = LoadAt(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Chunking.Mode != "cdc" || c.Chunking.Size != 0 || c.Chunking.Average != 128 {
		t.Fatal(c.Chunking)
	}
	t.Setenv("HOBALIGHT_CHUNKING", "{mode: cdc, typo: 1}")
	if _, err = LoadAt(name, dir); err == nil {
		t.Fatal("accepted unknown field")
	}
}
