package config

import "golang.org/x/sys/unix"

const (
	getPasswordMode   = unix.TIOCGETA
	setPasswordMode   = unix.TIOCSETA
	flushPasswordMode = unix.TIOCSETAF
)
