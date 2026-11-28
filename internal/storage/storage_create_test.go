package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageCreateOnlyOneWinner(t *testing.T) {
	for _, memory := range []bool{false, true} {
		t.Run(fmt.Sprint(memory), func(t *testing.T) {
			var backend storageBackend = &filesystemStorage{root: t.TempDir()}
			if memory {
				backend = newMemoryStorage()
			}
			key := objectKey(hash([]byte("same name")) + "B")
			type result struct {
				content string
				err     error
			}
			results := make(chan result, 24)
			for i := 0; i < cap(results); i++ {
				go func(i int) {
					data := fmt.Sprintf("content-%d", i)
					results <- result{data, backend.Create(key, strings.NewReader(data))}
				}(i)
			}
			winner := ""
			for i := 0; i < cap(results); i++ {
				r := <-results
				if r.err == nil {
					if winner != "" {
						t.Fatal("multiple successful creates")
					}
					winner = r.content
				} else if !errors.Is(r.err, fs.ErrExist) {
					t.Errorf("unexpected error: %v", r.err)
				}
			}
			data, err := backend.Read(key)
			must(t, err)
			if winner == "" || string(data) != winner {
				t.Fatalf("winner %q stored %q", winner, data)
			}
			if err := backend.Create(key, strings.NewReader(winner)); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("identical retry must fail: %v", err)
			}
		})
	}
}

type brokenCreateReader struct{}

func (brokenCreateReader) Read(p []byte) (int, error) { return copy(p, "partial"), io.ErrUnexpectedEOF }
func TestStorageCreateFailedUploadLeavesNoObject(t *testing.T) {
	b := &filesystemStorage{root: t.TempDir()}
	key := objectKey(hash([]byte("object")) + "B")
	if err := b.Create(key, brokenCreateReader{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if _, err := b.Read(key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partial object published: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(b.name(key)))
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("temporary upload leaked")
	}
	must(t, b.Create(key, strings.NewReader("complete")))
}
