package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreExclusiveCopyTimestampPrecision(t *testing.T) {
	for _, ns := range []int64{999999999, 123456789} {
		modified := time.Unix(1700000000, ns)
		t.Run(modified.Format("05.000000000"), func(t *testing.T) {
			dir := t.TempDir()
			stage, target := filepath.Join(dir, "stage"), filepath.Join(dir, "target")
			writeFile(t, stage, []byte("data"))
			must(t, os.Chtimes(stage, modified, modified))
			reference, err := os.Stat(stage)
			must(t, err)
			must(t, copyRestoredFile(t.Context(), stage, target, 4, modified))
			restored, err := os.Stat(target)
			must(t, err)
			if !restored.ModTime().Equal(reference.ModTime()) {
				t.Fatalf("exclusive copy mtime %v, os.Chtimes on same filesystem %v", restored.ModTime(), reference.ModTime())
			}
		})
	}
}
