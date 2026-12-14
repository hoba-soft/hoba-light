package agent

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func TestMCPBackupProgressAcrossUnequalSources(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	first, last := filepath.Join(root, "first"), filepath.Join(root, "last")
	writeFile(t, filepath.Join(first, "one"), []byte("one"))
	writeFile(t, filepath.Join(first, "two"), []byte("two"))
	writeFile(t, filepath.Join(last, "three"), []byte("three"))
	dirs := []config.Source{{Path: first}, {Path: filepath.Join(root, "missing")}, {Path: last}}
	var jobs backupJobs
	defer jobs.close()
	var cli bytes.Buffer
	var updates []progressUpdate
	initial, done, err := jobs.start(context.Background(), func(_ context.Context, report func(progressUpdate)) (*mcpSession, error) {
		result, err := s.runBackup(dirs, "", "", io.Discard, &cli, func(p progressUpdate) {
			updates = append(updates, p)
			report(p)
		})
		session := describeMCPSession(result.id, result.session)
		return &session, err
	})
	must(t, err)
	<-done
	status, err := jobs.status(initial.RunID)
	must(t, err)
	var prev progressUpdate
	var firstBytes int64
	for _, p := range updates {
		if p.done < prev.done || p.total < prev.total || p.errors < prev.errors || p.addedBytes < prev.addedBytes {
			t.Fatalf("progress reset from %+v to %+v", prev, p)
		}
		if !p.scanning && p.total < 3 {
			t.Errorf("premature final total: %+v", p)
		}
		if p.done == 2 {
			firstBytes = p.addedBytes
		}
		prev = p
	}
	p := status.Progress
	if status.Status != sessionCompletedWithErrors || p == nil || p.Processed != 3 || p.Total != 3 || p.Scanning || p.Errors != 1 || firstBytes <= 0 || p.AddedBytes <= firstBytes {
		t.Fatalf("unexpected status %s, progress %+v, first source bytes %d", status.Status, p, firstBytes)
	}
	for _, want := range []string{"Progress: 2/2 (100%)", "Progress: 1/1 (100%)"} {
		if !strings.Contains(cli.String(), want) {
			t.Fatalf("missing source progress %q in %s", want, cli.String())
		}
	}
}
