package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidSourceConfig(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "config.yaml")
	for _, tc := range []struct{ entry, want string }{
		{"{exclude: ['*.log']}", "requires a non-empty path"},
		{"{path: ''}", "requires a non-empty path"},
		{"{path: photos, excludes: ['*.log']}", "unknown source field"},
		{"{path: photos, exclude: ['!keep']}", "invalid exclude pattern"},
		{"{path: photos, exclude: '*.log'}", "cannot unmarshal"},
		{"{path: photos, path: other}", "already defined"},
		{"[photos]", "expected a source path"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			if err := os.WriteFile(name, []byte("directories:\n  - "+tc.entry+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadAt(name, dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}
