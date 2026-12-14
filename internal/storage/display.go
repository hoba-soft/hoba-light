package storage

import (
	"github.com/hoba-soft/hoba-light/internal/display"
)

func browserText(s string) string            { return display.Text(s) }
func browserClip(s string, width int) string { return display.Clip(s, width) }
func browserPath(s string, width int) string { return display.Path(s, width) }
