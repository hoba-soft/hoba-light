package storage

import (
	"path/filepath"
	"time"
)

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func portable(p string) string { return filepath.ToSlash(p) }
