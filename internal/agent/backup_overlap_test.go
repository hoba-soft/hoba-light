package agent

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func TestCombinedBackupKeepsConsistentTreeWhenAFileBecomesADirectory(t *testing.T) {
	for _, firstIsDirectory := range []bool{false, true} {
		name := "file becomes directory"
		if firstIsDirectory {
			name = "directory becomes file"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s := newStore(t, filepath.Join(root, "store"))
			source := filepath.Join(root, "source")
			item := filepath.Join(source, "item")
			child := filepath.Join(item, "child")
			dest := filepath.Join(root, "restore")
			firstPath := item
			firstRelative := "item"
			var change func()
			if firstIsDirectory {
				firstPath = child
				firstRelative = "item/child"
				writeFile(t, child, []byte("first"))
				change = func() {
					must(t, os.Remove(child))
					must(t, os.Remove(item))
					writeFile(t, item, []byte("second"))
				}
			} else {
				writeFile(t, item, []byte("first"))
				change = func() {
					must(t, os.Remove(item))
					writeFile(t, child, []byte("second"))
				}
			}
			var once sync.Once
			result, err := s.runBackup([]config.Source{{Path: source}, {Path: source}}, "", "", io.Discard, io.Discard, func(update progressUpdate) {
				if update.total == 1 && update.done == 1 && update.current == firstPath {
					once.Do(func() {
						change()
						writeFile(t, filepath.Join(source, "sibling"), []byte("later"))
					})
				}
			})
			var partial *partialBackupError
			if !errors.As(err, &partial) || result.session.CompletionStatus() != sessionCompletedWithErrors || len(result.session.Files) != 2 {
				t.Fatalf("wanted two consistent files and a partial result, got %+v, %v", result.session, err)
			}
			if result.session.Sources[0].Status != sessionCompleted || result.session.Sources[1].Status != sessionCompletedWithErrors {
				t.Fatalf("wrong source statuses: %+v", result.session.Sources)
			}
			expectedPath, err := result.session.SessionPath(portable(filepath.Join(source, filepath.FromSlash(firstRelative))))
			must(t, err)
			must(t, s.restoreTo(result.id, dest, "", io.Discard))
			if got := string(readFile(t, filepath.Join(dest, filepath.FromSlash(expectedPath)))); got != "first" {
				t.Fatalf("restore did not preserve the earlier entry: %q", got)
			}
			sibling, err := result.session.SessionPath(portable(filepath.Join(source, "sibling")))
			must(t, err)
			if got := string(readFile(t, filepath.Join(dest, filepath.FromSlash(sibling)))); got != "later" {
				t.Fatalf("restore did not include the later unaffected entry: %q", got)
			}
			var verification bytes.Buffer
			if err := s.verify([]string{result.id}, &verification); err == nil || !strings.Contains(verification.String(), "0 integrity issues") {
				t.Fatalf("a reported backup error must not damage the stored tree: %v\n%s", err, verification.String())
			}
		})
	}
}
