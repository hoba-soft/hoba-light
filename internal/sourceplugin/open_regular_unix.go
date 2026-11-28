//go:build unix

package sourceplugin

import (
	"os"

	"golang.org/x/sys/unix"
)

func openForInspection(name string) (*os.File, error) {
	// Without O_NONBLOCK, opening a FIFO would wait for a writer before we
	// can check the descriptor type. The flag has no effect on regular I/O.
	const flags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := unix.Open(name, flags, 0)
	for err == unix.EINTR {
		fd, err = unix.Open(name, flags, 0)
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}
