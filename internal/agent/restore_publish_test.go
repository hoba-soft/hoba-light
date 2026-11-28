package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type pausingRestoreReader struct {
	paused chan struct{}
	resume chan struct{}
	first  bool
}

func (r *pausingRestoreReader) Read(p []byte) (int, error) {
	if !r.first {
		r.first = true
		return copy(p, "first "), nil
	}
	close(r.paused)
	<-r.resume
	return copy(p, "second"), io.EOF
}

func TestRestorePublishesOnlyCompletedFiles(t *testing.T) {
	for _, scenario := range []string{"complete", "cancel", "competing file"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "restored")
			reader := &pausingRestoreReader{paused: make(chan struct{}), resume: make(chan struct{})}
			modified := time.Unix(1700000000, 0)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- publishRestoredFile(ctx, reader, target, int64(len("first second")), modified)
			}()
			defer func() {
				// Also release and join on an assertion failure before the copy resumes.
				if reader.resume != nil {
					close(reader.resume)
					<-done
				}
			}()
			select {
			case <-reader.paused:
			case <-time.After(5 * time.Second):
				t.Fatal("restore did not start writing")
			}
			if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("target became visible before restore completed: %v", err)
			}
			switch scenario {
			case "cancel":
				cancel()
			case "competing file":
				must(t, os.WriteFile(target, []byte("other writer"), 0600))
			}
			close(reader.resume)
			err := <-done
			reader.resume = nil
			switch scenario {
			case "complete":
				must(t, err)
				if got := string(readFile(t, target)); got != "first second" {
					t.Fatalf("unexpected restored file %q", got)
				}
				info, err := os.Stat(target)
				must(t, err)
				if !info.ModTime().Equal(modified) {
					t.Fatalf("restored mtime = %v", info.ModTime())
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("restore error = %v", err)
				}
				if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("canceled restore left a destination: %v", err)
				}
			case "competing file":
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("restore error = %v", err)
				}
				if got := string(readFile(t, target)); got != "other writer" {
					t.Fatalf("restore changed the competing file: %q", got)
				}
			}
			stages, err := filepath.Glob(filepath.Join(dir, ".hobalight-restore-*"))
			must(t, err)
			if len(stages) != 0 {
				t.Fatalf("restore left staging files: %v", stages)
			}
		})
	}
}

func TestRestoreSummarizesAllFailuresWithBoundedDetails(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	dest := filepath.Join(root, "destination")
	for i := 0; i < maxRestoreIssues+1; i++ {
		name := fmt.Sprintf("file-%02d", i)
		writeFile(t, filepath.Join(source, name), []byte("backup"))
		writeFile(t, filepath.Join(dest, name), []byte("existing"))
	}
	writeFile(t, filepath.Join(source, "ok"), []byte("success"))
	s := newStore(t, filepath.Join(root, "store"))
	id, err := s.backup(source)
	must(t, err)
	var output strings.Builder
	result, err := s.restoreResolved(id, "", dest, &output)
	if err == nil || result.count != 1 || result.failed != maxRestoreIssues+1 || len(result.failures) != maxRestoreIssues {
		t.Fatalf("unexpected restore result: %+v, error %v", result, err)
	}
	if !strings.Contains(output.String(), "file-20") {
		t.Fatalf("CLI output lost detail beyond the structured result cap: %s", output.String())
	}
	for i, issue := range result.failures {
		want := fmt.Sprintf("file-%02d", i)
		if filepath.Base(issue.Path) != want || issue.Error == "" || !validID(issue.FileID, 'F') {
			t.Errorf("unexpected restore issue: %+v", issue)
		}
	}
	if got := string(readFile(t, filepath.Join(dest, "ok"))); got != "success" {
		t.Fatalf("restore failed to keep intact data: %q", got)
	}
}

type restoreBeforeBlobTransport struct {
	http.RoundTripper
	blob       string
	beforeRead func()
}

func (transport restoreBeforeBlobTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, transport.blob) {
		transport.beforeRead()
	}
	return transport.RoundTripper.RoundTrip(request)
}

func TestRestoreChecksCompetingFileBeforeReportingSuccess(t *testing.T) {
	for _, data := range []string{"content", "competing file"} {
		t.Run(data, func(t *testing.T) {
			s, id, _, blob := verifyFixture(t)
			_, files, err := s.sessionFiles(id)
			must(t, err)
			file := files[0].metadata
			dest := t.TempDir()
			target := filepath.Join(dest, "file")
			created := false
			s.client.HTTP.Transport = restoreBeforeBlobTransport{
				RoundTripper: s.client.HTTP.Transport,
				blob:         blob,
				beforeRead: func() {
					if !created {
						created = true
						writeFile(t, target, []byte(data))
					}
				},
			}
			err = s.restoreFile(file, dest, "file")
			if !created {
				t.Fatal("test did not install the competing file")
			}
			if data == "content" {
				must(t, err)
				info, err := os.Stat(target)
				must(t, err)
				want, err := time.Parse(time.RFC3339Nano, file.Modified)
				must(t, err)
				if !info.ModTime().Equal(want) {
					t.Fatalf("existing identical file mtime = %v, want %v", info.ModTime(), want)
				}
			} else if err == nil || !strings.Contains(err.Error(), "different content") {
				t.Fatalf("restore accepted a conflicting file: %v", err)
			}
			if got := string(readFile(t, target)); got != data {
				t.Fatalf("competing file changed to %q", got)
			}
		})
	}
}
