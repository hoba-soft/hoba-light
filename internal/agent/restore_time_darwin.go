package agent

import (
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func setRestoreTime(file *os.File, modified time.Time) error {
	// fsetattrlist accepts nanosecond times on the reserved descriptor, even
	// when another writer has replaced its directory entry.
	attrs := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_MODTIME | unix.ATTR_CMN_ACCTIME,
	}
	stamp, err := unix.TimeToTimespec(modified)
	if err != nil {
		return err
	}
	times := [2]unix.Timespec{stamp, stamp}
	_, _, errno := syscall.Syscall6(unix.SYS_FSETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&times)), unsafe.Sizeof(times), 0, 0)
	runtime.KeepAlive(file)
	switch errno {
	case 0:
		return nil
	case unix.ENOTSUP, unix.EOPNOTSUPP, unix.ENOSYS, unix.EINVAL:
		// Filesystems without attribute-list support only get microseconds.
		// Truncate instead of rounding up into the following second.
		tv := unix.Timeval{Sec: stamp.Sec, Usec: int32(stamp.Nsec / 1000)}
		return unix.Futimes(int(file.Fd()), []unix.Timeval{tv, tv})
	default:
		return errno
	}
}
