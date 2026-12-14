package agent

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func portable(p string) string { return filepath.ToSlash(p) }

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func canonical(p string) string {
	if v, err := filepath.EvalSymlinks(p); err == nil {
		return v
	}
	return p
}

// nativeRelative converts a validated session path into a path for the local
// filesystem, rejecting names that the local platform would interpret
// differently (separators, drive letters, or alternate data streams).
func nativeRelative(rel string) (string, error) {
	if !model.ValidRelative(rel) {
		return "", errors.New("unsafe relative path")
	}
	if runtime.GOOS == "windows" {
		for _, part := range strings.Split(rel, "/") {
			if !validWindowsComponent(part) {
				return "", fmt.Errorf("file name %q cannot be restored on Windows", part)
			}
		}
	}
	return filepath.FromSlash(rel), nil
}

// Windows may normalize these names to a different path or open a device.
// Keep this check at restore time so archives retain their original names.
func validWindowsComponent(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, `/\:*?"<>|`) ||
		strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}
