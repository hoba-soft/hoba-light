//go:build !windows

package agent

import "os"

func enableBrowserOutput(*os.File) (func(), error) { return func() {}, nil }
