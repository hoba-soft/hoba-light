package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestoreCommandCancellation(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	id, err := s.backup(source)
	must(t, err)
	dest := filepath.Join(root, "dest")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.client.Context = ctx
	s.progress = func(p progressUpdate) {
		// Cancel after all metadata requests, before the first local write.
		if p.operation == "Restore" && p.total == 1 && p.done == 0 {
			cancel()
		}
	}
	if err = s.restoreCommand([]string{id, ".", dest}, true, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	entries, err := os.ReadDir(dest)
	must(t, err)
	if len(entries) > 0 {
		t.Fatalf("unexpected destination files: %v", entries)
	}
}

func TestRestoreFailedSession(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("data"))
	id, err := s.backup(source)
	must(t, err)
	var session Session
	must(t, s.read(id, 'S', &session))
	partial, _ := s.saveFailedBackup(session, errors.New("source error"))
	dest := filepath.Join(root, "dest")
	must(t, s.restoreCommand([]string{partial.id, "file", dest}, true, io.Discard))
	if string(readFile(t, filepath.Join(dest, "file"))) != "data" {
		t.Fatal("missing intact file")
	}
	session.Files = nil
	empty, _ := s.saveFailedBackup(session, errors.New("source error"))
	dest = filepath.Join(root, "empty")
	if err = s.restoreCommand([]string{empty.id, ".", dest}, true, io.Discard); err == nil {
		t.Fatal("empty failed session succeeded")
	}
	out, err := restoreMCP(t.Context(), s, mcpRestoreArgs{ID: empty.id, Destination: dest})
	must(t, err)
	if out.Status != sessionFailed || out.Error == "" || out.Restored != 0 {
		t.Fatalf("unexpected response: %+v", out)
	}
	if _, err = os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("unexpected destination: %v", err)
	}
}

type replaceRestoreContext struct {
	context.Context
	replace func()
}

func (c *replaceRestoreContext) Err() error {
	if c.replace != nil {
		c.replace()
	}
	return c.Context.Err()
}

func TestRestoreCopyRejectsReplacement(t *testing.T) {
	for _, kind := range []string{"symlink", "file"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			from, to := filepath.Join(dir, "stage"), filepath.Join(dir, "target")
			victim := filepath.Join(dir, "victim")
			writeFile(t, from, []byte("data"))
			writeFile(t, victim, []byte("keep"))
			before, err := os.Stat(victim)
			must(t, err)
			ctx := &replaceRestoreContext{Context: t.Context()}
			ctx.replace = func() {
				if _, err := os.Lstat(to); os.IsNotExist(err) {
					return
				}
				ctx.replace = nil
				if err := os.Rename(to, to+".moved"); err != nil {
					t.Skip(err)
				}
				if kind == "symlink" {
					if err := os.Symlink(victim, to); err != nil {
						t.Skip(err)
					}
				} else {
					must(t, os.Rename(victim, to))
				}
			}
			err = copyRestoredFile(ctx, from, to, 4, time.Unix(1000000000, 0))
			if err == nil || ctx.replace != nil {
				t.Fatalf("expected replacement failure: %v", err)
			}
			after, err := os.Stat(to)
			must(t, err)
			if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || string(readFile(t, to)) != "keep" {
				t.Fatal("replacement modified")
			}
		})
	}
}

func TestRestoreInterruptedRequestPreservesCleanupError(t *testing.T) {
	for _, phase := range []string{"metadata", "content"} {
		t.Run(phase, func(t *testing.T) {
			s, id, file, blob := verifyFixture(t)
			target := blob
			if phase == "metadata" {
				target = file
			}
			dest := filepath.Join(t.TempDir(), "restore")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.client.Context = ctx
			cleanup := errors.New("temporary file cleanup failed")
			transport := s.client.HTTP.Transport
			s.client.HTTP.Transport = backupProbeTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet && r.URL.Path == "/objects/"+target {
					cancel()
					return nil, errors.Join(r.Context().Err(), cleanup)
				}
				return transport.RoundTrip(r)
			})
			err := s.restoreCommand([]string{id, ".", dest}, true, io.Discard)
			if !errors.Is(err, context.Canceled) || !errors.Is(err, cleanup) {
				t.Fatalf("missing request error: %v", err)
			}
			if phase == "metadata" {
				if _, err := os.Stat(dest); !os.IsNotExist(err) {
					t.Fatalf("metadata cancellation touched destination: %v", err)
				}
			} else {
				entries, err := os.ReadDir(dest)
				must(t, err)
				if len(entries) != 0 {
					t.Fatalf("staging files left behind: %v", entries)
				}
			}
			closeErr := errors.New("client close failed")
			result := restoreCLIResult(ctx, errors.Join(err, closeErr))
			for _, cause := range []error{context.Canceled, cleanup, closeErr} {
				if !errors.Is(result, cause) || !strings.Contains(result.Error(), cause.Error()) {
					t.Fatalf("CLI lost %v: %v", cause, result)
				}
			}
		})
	}
}

func TestRestoreCLIInterruption(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, err := range []error{nil, context.Canceled, errors.Join(context.Canceled, nil)} {
		if got := restoreCLIResult(ctx, err); got.Error() != "restore interrupted: context canceled" {
			t.Fatalf("unexpected interruption: %v", got)
		}
	}
}
