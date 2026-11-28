//go:build !windows

package objectapi

import (
	"errors"
	"syscall"
)

func portUnavailable(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
