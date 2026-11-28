package sourceplugin

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilesystemDetectsChangesBeforeAndDuringRead(t *testing.T) {
	for _, timing := range []string{"before open", "after open"} {
		t.Run(timing, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input")
			must(t, os.WriteFile(path, []byte("original"), 0600))
			client, err := Embedded(t.Context())
			must(t, err)
			t.Cleanup(func() { must(t, client.Close()) })
			_, err = client.Scan(ScanRequest{Source: path})
			must(t, err)
			reply, err := client.Next()
			must(t, err)
			if len(reply.Entries) != 1 {
				t.Fatalf("expected one entry: %+v", reply)
			}
			id := reply.Entries[0].ID
			if timing == "before open" {
				must(t, os.WriteFile(path, []byte("longer replacement"), 0600))
				file, err := client.Open(id)
				if err == nil {
					_ = file.Close()
					t.Fatal("opened a file that changed after scanning")
				}
				if !strings.Contains(err.Error(), "changed after scanning") {
					t.Fatal(err)
				}
				return
			}
			file, err := client.Open(id)
			must(t, err)
			defer file.Close()
			must(t, os.WriteFile(path, []byte("longer replacement"), 0600))
			data, err := io.ReadAll(file)
			must(t, err)
			if !bytes.Equal(data, []byte("longer replacement")) {
				t.Fatalf("unexpected file content %q", data)
			}
			if err := file.Check(); err == nil || !strings.Contains(err.Error(), "changed while reading") {
				t.Fatalf("expected change detection, got %v", err)
			}
		})
	}
}

func TestFilesystemCancellationClosesUndrainedScan(t *testing.T) {
	root := t.TempDir()
	for i := range 200 {
		must(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%03d", i)), nil, 0600))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client, err := Embedded(ctx)
	must(t, err)
	_, err = client.Scan(ScanRequest{Source: root})
	must(t, err)
	cancel()
	must(t, client.Close())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
