package agent

import (
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func setRestoreTime(file *os.File, modified time.Time) error {
	stamp, err := unix.TimeToTimespec(modified)
	if err != nil {
		return err
	}
	times := [2]unix.Timespec{stamp, stamp}
	// Linux implements futimens as utimensat(fd, NULL, times, 0). Unlike
	// passing an empty string, this works on kernels older than 5.8 too.
	_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, file.Fd(), 0, uintptr(unsafe.Pointer(&times[0])), 0, 0, 0)
	runtime.KeepAlive(file)
	if errno != 0 {
		return errno
	}
	return nil
}
