package config

import "golang.org/x/sys/unix"

const (
	getPasswordMode   = unix.TCGETS
	setPasswordMode   = unix.TCSETS
	flushPasswordMode = unix.TCSETSF
)
