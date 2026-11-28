//go:build !darwin && !linux && !windows

package atomicfile

import "os"

func PublishNew(from, to string) error { return os.Link(from, to) }
