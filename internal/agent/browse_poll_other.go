//go:build !darwin && !linux

package agent

import "time"

func browseInputReady(int, time.Time) bool { return false }
