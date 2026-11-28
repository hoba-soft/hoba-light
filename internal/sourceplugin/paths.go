package sourceplugin

import (
	"path/filepath"
	"strings"
	"time"
)

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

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
