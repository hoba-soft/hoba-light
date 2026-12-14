package agent

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func setRestoreTime(file *os.File, modified time.Time) error {
	stamp := windows.NsecToFiletime(modified.UnixNano())
	return windows.SetFileTime(windows.Handle(file.Fd()), nil, &stamp, &stamp)
}
