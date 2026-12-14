//go:build !windows

package agent

import "os"

func enableBrowserOutput(*os.File) (func() error, error) { return func() error { return nil }, nil }
