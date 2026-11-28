package objectapi

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows excluded TCP ranges report WSAEACCES even on unprivileged ports.
func portUnavailable(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windows.WSAEACCES)
}
