package storage

import (
	"io"
	"time"

	"github.com/hoba-soft/hoba-light/internal/display"
)

type progressUpdate = display.Progress

func progressPrinter(out io.Writer) func(progressUpdate) {
	return display.ProgressPrinter(out, time.Now, displaySize)
}

func (s *Storage) reportErrors(operation string, done, total int, current string, failures int) {
	if s.progress != nil {
		s.progress(progressUpdate{Operation: operation, Done: done, Total: total, Current: current, Errors: failures})
	}
}
