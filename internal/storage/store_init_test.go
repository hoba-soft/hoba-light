package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConcurrentStoreInitialization(t *testing.T) {
	for _, state := range []string{"missing", "empty", "config"} {
		t.Run(state, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "storage")
			switch state {
			case "empty":
				must(t, os.Mkdir(root, 0700))
			case "config":
				writeFile(t, filepath.Join(root, "hobalight.conf"), []byte("storage: .\n"))
			}
			start := make(chan struct{})
			const openers = 24
			results := make(chan error, openers)
			for range openers {
				go func() {
					<-start
					_, err := openStore(root)
					results <- err
				}()
			}
			close(start)
			for range openers {
				if err := <-results; err != nil {
					t.Error(err)
				}
			}
			_, err := readStore(root)
			must(t, err)
			if marker := string(readFile(t, filepath.Join(root, storeMarker))); marker != "format: 1\n" {
				t.Fatalf("ready marker changed format: %q", marker)
			}
		})
	}
}

func TestResumeStoreInitialization(t *testing.T) {
	for _, phase := range []string{"staged", "claimed", "objects-created"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, storeInitStage, "marker-abandoned"), []byte("format:"))
			if phase != "staged" {
				must(t, claimStoreInitialization(root))
				info, err := readStoreInfo(root)
				must(t, err)
				if !info.pending() || info.Format == storeFormat {
					t.Fatalf("pending marker is compatible with an older reader: %+v", info)
				}
			}
			if phase == "objects-created" {
				must(t, os.Mkdir(filepath.Join(root, "objects"), 0700))
			}
			if _, err := readStore(root); err == nil {
				t.Fatal("read-only opener accepted an incomplete store")
			}
			_, err := openStore(root)
			must(t, err)
			_, err = readStore(root)
			must(t, err)
		})
	}
}

func TestStoreInitializationRefusesForeignData(t *testing.T) {
	for _, tc := range []struct {
		name, entry string
		pending     bool
	}{
		{"unmarked data", "unrelated", false},
		{"unmarked incomplete namespace", "objects/unknown", false},
		{"foreign staging data", storeInitStage + "/unknown", false},
		{"pending unrelated data", "unrelated", true},
		{"pending populated objects", "objects/unknown", true},
		{"pending non-directory objects", "objects", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.pending {
				must(t, claimStoreInitialization(root))
			}
			foreign := filepath.Join(root, filepath.FromSlash(tc.entry))
			writeFile(t, foreign, []byte("foreign"))
			if _, err := openStore(root); err == nil {
				t.Fatal("adopted foreign data")
			}
			if string(readFile(t, foreign)) != "foreign" {
				t.Fatal("initialization modified foreign data")
			}
			if tc.pending {
				info, err := readStoreInfo(root)
				must(t, err)
				if !info.pending() {
					t.Fatal("initialization finalized despite foreign data")
				}
			} else if _, err := os.Stat(filepath.Join(root, storeMarker)); !os.IsNotExist(err) {
				t.Fatalf("initialization claimed a foreign store: %v", err)
			}
		})
	}
}

func TestOpenStorePreservesLegacyReadyMarker(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, storeMarker)
	want := "# ready store from an older version\nformat: 1\n"
	writeFile(t, marker, []byte(want))
	must(t, os.Mkdir(filepath.Join(root, "objects"), 0700))
	_, err := openStore(root)
	must(t, err)
	if got := string(readFile(t, marker)); got != want {
		t.Fatalf("opening a ready store changed metadata: %q", got)
	}
}
