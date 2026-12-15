package display

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/term"
)

type Progress struct {
	Operation   string
	Done, Total int
	Current     string
	Errors      int
	AddedBytes  int64
	Scanning    bool
}

func (p Progress) Text(formatSize func(int64) string) string {
	label := p.Operation
	if label == "Backup" {
		label = "Progress"
	}
	if p.Total < 0 && p.Operation == "Verify" {
		return fmt.Sprintf("Verify: %d objects checked, %d issues", p.Done, p.Errors)
	}
	if p.Total < 0 && p.Operation == "Restore" {
		if p.Done == 0 {
			return "Restore: preparing files"
		}
		return fmt.Sprintf("Restore: preparing files (%d checked)", p.Done)
	}
	if p.Total < 0 {
		return fmt.Sprintf("%s: counting files (%d found)", label, p.Done)
	}
	percent := 100
	if p.Total > 0 {
		percent = 100 * p.Done / p.Total
	}
	text := fmt.Sprintf("%s: %d/%d (%d%%)", label, p.Done, p.Total, percent)
	if p.Scanning {
		text = fmt.Sprintf("%s: %d/%d (%d%% of files found, scanning)", label, p.Done, p.Total, percent)
		if p.Total == 0 {
			text = fmt.Sprintf("%s: counting files (0 found)", label)
		}
	}
	if p.Errors > 0 {
		suffix := "errors"
		if p.Errors == 1 {
			suffix = "error"
		}
		text += fmt.Sprintf("  %d %s", p.Errors, suffix)
	}
	if p.Operation == "Backup" {
		text += "  " + formatSize(p.AddedBytes) + " added"
	}
	return text
}

func Elapsed(elapsed time.Duration) string {
	seconds := max(0, int64(elapsed/time.Second))
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

func ProgressPrinter(out io.Writer, now func() time.Time, formatSize func(int64) string) func(Progress) {
	var last, started time.Time
	lastOperation := ""
	lastTotal := -2
	terminal := false
	if f, ok := out.(*os.File); ok {
		terminal = term.IsTerminal(int(f.Fd()))
	}
	return func(p Progress) {
		currentTime := now()
		if started.IsZero() || p.Operation != lastOperation || (p.Total < 0 && p.Done == 0) {
			started = currentTime
		}
		complete := !p.Scanning && p.Total >= 0 && p.Done == p.Total
		phaseStart := p.Done == 0 && (p.Operation != lastOperation || p.Total != lastTotal)
		if !phaseStart && !complete && currentTime.Sub(last) < 150*time.Millisecond {
			return
		}
		last = currentTime
		lastOperation, lastTotal = p.Operation, p.Total
		text := p.Text(formatSize) + " [" + Elapsed(currentTime.Sub(started)) + "]"
		if p.Current != "" && !(p.Operation == "Backup" && complete) {
			text += "  " + Text(filepath.ToSlash(p.Current))
		}
		if terminal {
			if f, ok := out.(*os.File); ok {
				if width, _, err := term.GetSize(int(f.Fd())); err == nil {
					text = Clip(text, max(1, width-1))
				}
			}
			fmt.Fprint(out, "\r\x1b[K", text)
			if complete || p.Operation == "Restore" {
				fmt.Fprintln(out)
			}
		} else {
			fmt.Fprintln(out, text)
		}
	}
}
