//go:build !darwin && !linux

package agent

import "golang.org/x/term"

func browseSignalMode(fd int, original *term.State) error { return term.Restore(fd, original) }
