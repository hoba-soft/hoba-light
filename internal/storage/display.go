package storage

import (
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

func browserText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
func browserClip(s string, width int) string {
	return runewidth.Truncate(browserText(s), max(0, width), "...")
}

// Preserve both the beginning and end, giving the file name more room.
// Work in terminal columns and whole graphemes, including emoji and accents.
func browserPath(s string, width int) string {
	s = browserText(s)
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	var clusters []string
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		clusters = append(clusters, g.Str())
	}
	left, used := 0, 0
	for left < len(clusters) {
		size := runewidth.StringWidth(clusters[left])
		if used+size > (width-1)/3 {
			break
		}
		used += size
		left++
	}
	right := len(clusters)
	remaining := width - 1 - used
	for right > left {
		size := runewidth.StringWidth(clusters[right-1])
		if size > remaining {
			break
		}
		remaining -= size
		right--
	}
	return strings.Join(clusters[:left], "") + "…" + strings.Join(clusters[right:], "")
}
