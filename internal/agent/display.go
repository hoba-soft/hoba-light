package agent

import (
	"strings"

	"github.com/hoba-soft/hoba-light/internal/display"
	"github.com/mattn/go-runewidth"
)

func displayText(s string) string            { return display.Text(s) }
func displayClip(s string, width int) string { return display.Clip(s, width) }
func displayPath(s string, width int) string { return display.Path(s, width) }

func displayRight(text string, width int) string {
	text = displayClip(text, width)
	return strings.Repeat(" ", max(0, width-runewidth.StringWidth(text))) + text
}
