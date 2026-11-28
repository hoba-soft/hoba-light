package agent

import (
	"fmt"
	"io"
	"time"
)

type backupFileWrites struct {
	added        map[string]int64
	newFile      bool
	reused       bool
	publications int
	bytes        int64
}
type backupSummary struct {
	processed, newFiles, failed            int
	reused, writes, otherErrors            int
	logicalBytes, writtenBytes, addedBytes int64
	elapsed                                time.Duration
}

func (b backupSummary) print(w io.Writer) error {
	_, err := fmt.Fprintf(w, "Files: %d processed, %d new, %d errors\n", b.processed, b.newFiles, b.failed+b.otherErrors)
	return err
}
