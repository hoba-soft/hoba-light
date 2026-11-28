package integration

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentValidatesBackupAndRefreshBeforeOpeningRepository(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"refresh extra", []string{"refresh", "extra"}, "usage: refresh"},
		{"empty backup source", []string{"backup", ""}, "backup source must not be empty"},
		{"empty source after separator", []string{"backup", "--", ""}, "backup source must not be empty"},
		{"comment without value", []string{"backup", "--comment"}, "--comment requires text"},
		{"unexpected option", []string{"backup", "--unknown"}, "unknown backup option"},
		{"extra source", []string{"backup", "first", "second"}, "backup accepts one file or directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			c := &cliTest{t: t, root: root, storage: filepath.Join(root, "storage")}
			c.fails(tc.want, tc.args...)
			for _, path := range []string{filepath.Join(root, "home"), c.storage} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("invalid command created %q: stat returned %v", path, err)
				}
			}
		})
	}
}

func TestAgentBackupKeepsCommentPrecedenceAndImplicitPaths(t *testing.T) {
	c := newCLI(t)
	file := filepath.Join(c.source, "file")
	writeFile(t, file, []byte("sample"))

	c.ok("--comment", "global", "backup", "--comment", "local", file)
	if ref := latestRef(c.refs()); ref.Comment != "local" {
		t.Fatalf("command comment did not override the global flag: %+v", ref)
	}

	c.ok("-c", "implicit", file)
	sessions := c.refs()
	if len(sessions) != 2 || latestRef(sessions).Comment != "implicit" {
		t.Fatalf("implicit source backup lost its comment: %+v", sessions)
	}
}
