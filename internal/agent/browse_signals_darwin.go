package agent

import (
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func browseSignalMode(fd int, _ *term.State) error {
	state, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return err
	}
	state.Lflag |= unix.ISIG
	state.Lflag &^= unix.ECHO | unix.ECHONL
	return unix.IoctlSetTermios(fd, unix.TIOCSETA, state)
}
