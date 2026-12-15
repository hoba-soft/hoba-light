package agent

import (
	"io"
	"time"

	"github.com/hoba-soft/hoba-light/internal/display"
)

type progressUpdate struct {
	operation   string
	done, total int
	current     string
	errors      int
	addedBytes  int64
	scanning    bool
}

func (p progressUpdate) displayProgress() display.Progress {
	return display.Progress{Operation: p.operation, Done: p.done, Total: p.total, Current: p.current,
		Errors: p.errors, AddedBytes: p.addedBytes, Scanning: p.scanning}
}

func (p progressUpdate) text() string { return p.displayProgress().Text(displaySize) }

func (s *Agent) report(operation string, done, total int, current string) {
	if s.progress != nil {
		s.progress(progressUpdate{operation: operation, done: done, total: total, current: current})
	}
}

func elapsedText(elapsed time.Duration) string { return display.Elapsed(elapsed) }

func progressPrinter(out io.Writer) func(progressUpdate) {
	return progressPrinterWithClock(out, time.Now)
}

func progressPrinterWithClock(out io.Writer, now func() time.Time) func(progressUpdate) {
	print := display.ProgressPrinter(out, now, displaySize)
	return func(p progressUpdate) { print(p.displayProgress()) }
}
