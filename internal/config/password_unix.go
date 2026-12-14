//go:build darwin || linux

package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Keep canonical line editing and signal handling while waiting without a
// blocked input goroutine. Discard a partial secret before restoring echo.
func readTerminalPassword(ctx context.Context, fd int, prompt string) (password []byte, err error) {
	old, err := unix.IoctlGetTermios(fd, getPasswordMode)
	if err != nil {
		return nil, err
	}
	mode := *old
	mode.Lflag &^= unix.ECHO | unix.ECHONL
	mode.Lflag |= unix.ICANON | unix.ISIG
	mode.Iflag |= unix.ICRNL
	if err = unix.IoctlSetTermios(fd, setPasswordMode, &mode); err != nil {
		return nil, err
	}
	defer func() {
		op := uint(setPasswordMode)
		if err != nil {
			op = flushPasswordMode
		}
		err = errors.Join(err, unix.IoctlSetTermios(fd, op, old))
	}()
	fmt.Fprint(os.Stderr, prompt)
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	var buf [4096]byte
	for {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		n, e := unix.Poll(poll, 50)
		if e == unix.EINTR || (e == nil && n == 0) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if poll[0].Revents&unix.POLLIN == 0 {
			return nil, io.EOF
		}
		n, e = unix.Read(fd, buf[:])
		if e == unix.EINTR {
			continue
		}
		if e != nil {
			return nil, e
		}
		if n == 0 {
			return nil, io.EOF
		}
		password = append(password, buf[:n]...)
		if password[len(password)-1] == '\n' {
			return password[:len(password)-1], ctx.Err()
		}
	}
}
