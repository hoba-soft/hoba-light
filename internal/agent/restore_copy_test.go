package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestoreExclusiveCopy(t *testing.T) {
	for _, scenario := range []string{"success", "existing", "symlink", "size mismatch", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			from, to := filepath.Join(dir, "stage"), filepath.Join(dir, "target")
			must(t, os.WriteFile(from, []byte("restored"), 0600))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			size := int64(8)
			switch scenario {
			case "existing":
				must(t, os.WriteFile(to, []byte("keep"), 0600))
			case "symlink":
				if err := os.Symlink(from, to); err != nil {
					t.Skip(err)
				}
			case "size mismatch":
				size++
			case "canceled":
				cancel()
			}
			modified := time.Unix(1700000000, 0)
			err := copyRestoredFile(ctx, from, to, size, modified)
			switch scenario {
			case "success":
				must(t, err)
				if string(readFile(t, to)) != "restored" {
					t.Fatal("wrong bytes")
				}
				info, e := os.Stat(to)
				must(t, e)
				if !info.ModTime().Equal(modified) {
					t.Fatal("mtime not preserved")
				}
			case "existing", "symlink":
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("expected conflict, got %v", err)
				}
				if scenario == "existing" && string(readFile(t, to)) != "keep" {
					t.Fatal("overwrote existing file")
				}
				if scenario == "symlink" {
					info, e := os.Lstat(to)
					must(t, e)
					if info.Mode()&os.ModeSymlink == 0 {
						t.Fatal("replaced symlink")
					}
				}
			default:
				if err == nil {
					t.Fatal("expected failure")
				}
				if _, e := os.Lstat(to); !errors.Is(e, os.ErrNotExist) {
					t.Fatalf("left partial file: %v", e)
				}
			}
			if string(readFile(t, from)) != "restored" {
				t.Fatal("modified source")
			}
		})
	}
}

// Opt in to exercising a real filesystem without touching existing user files.
func TestRestoreExternalFilesystem(t *testing.T) {
	root := os.Getenv("HOBALIGHT_TEST_RESTORE_ROOT")
	if root == "" {
		t.Skip("external filesystem not requested")
	}
	dir, err := os.MkdirTemp(root, ".hobalight-restore-test-")
	must(t, err)
	defer os.RemoveAll(dir)
	to := filepath.Join(dir, "restored.txt")
	modified := time.Unix(1700000000, 0)
	must(t, publishRestoredFile(context.Background(), strings.NewReader("restored"), to, 8, modified))
	if string(readFile(t, to)) != "restored" {
		t.Fatal("wrong restored content")
	}
	info, err := os.Stat(to)
	must(t, err)
	if !info.ModTime().Equal(modified) {
		t.Fatal("mtime not preserved")
	}
	err = publishRestoredFile(context.Background(), strings.NewReader("different"), to, 9, modified)
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected conflict: %v", err)
	}
	if string(readFile(t, to)) != "restored" {
		t.Fatal("overwrote destination")
	}
	stages, err := filepath.Glob(filepath.Join(dir, ".hobalight-restore-*"))
	must(t, err)
	if len(stages) != 0 {
		t.Fatal("left staging files")
	}
}

// Cancel after the initial check, once the destination has been reserved.
type restoreCopyCancelContext struct {
	context.Context
	calls int
}

func (c *restoreCopyCancelContext) Err() error {
	c.calls++
	if c.calls > 1 {
		return context.Canceled
	}
	return nil
}
func TestRestoreExclusiveCopyCancellationRemovesDestination(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "source"), filepath.Join(dir, "target")
	must(t, os.WriteFile(from, []byte("contents"), 0600))
	ctx := &restoreCopyCancelContext{Context: context.Background()}
	err := copyRestoredFile(ctx, from, to, 8, time.Now())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if _, err = os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial file left: %v", err)
	}
}
