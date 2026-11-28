package storage

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
)

type tableStats struct{ files, errors, size string }

type listingTable struct{ name, files, errors, size int }

func (t listingTable) row(name, hash string, s tableStats, width int) string {
	suffix := fmt.Sprintf("%8s  %*s  %*s  %*s", hash, t.files, s.files, t.errors, s.errors, t.size, s.size)
	nameWidth := t.name
	if width > 0 {
		nameWidth = max(1, width-runewidth.StringWidth(suffix)-2)
	}
	name = browserPath(name, nameWidth)
	return name + strings.Repeat(" ", max(0, nameWidth-runewidth.StringWidth(name))) + "  " + suffix
}
