package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

// Filesystems such as exFAT cannot publish with an exclusive rename. Reserve
// the destination with O_EXCL instead. Unlike atomic publication, a process
// crash during this fallback can leave a partial destination.
func copyRestoredFile(ctx context.Context, from, to string, size int64, modified time.Time) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	info, statErr := target.Stat()
	defer func() {
		err = errors.Join(err, target.Close())
		if err != nil && info != nil {
			if current, e := os.Lstat(to); e == nil && os.SameFile(info, current) {
				err = errors.Join(err, os.Remove(to))
			}
		}
	}()
	if statErr != nil {
		return statErr
	}
	written, err := io.Copy(target, restoreReader{ctx, source})
	if err != nil {
		return err
	}
	if written != size {
		return errors.New("restored size does not match file metadata")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Chtimes(to, modified, modified); err != nil {
		return err
	}
	return target.Sync()
}
