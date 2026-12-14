//go:build dragonfly || freebsd || netbsd || openbsd || solaris

package agent

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func setRestoreTime(file *os.File, modified time.Time) error {
	stamp := unix.NsecToTimeval(modified.UnixNano())
	return unix.Futimes(int(file.Fd()), []unix.Timeval{stamp, stamp})
}
