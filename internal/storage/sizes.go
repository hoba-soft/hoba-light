package storage

import (
	"fmt"
	"strings"
)

// displaySize reports logical file bytes, independent of compression or deduplication.
func displaySize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	for _, unit := range units {
		value /= 1024
		if value < 1024 || unit == units[len(units)-1] {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return "0 B"
}

// Keep damaged snapshots visible so browsing healthy sessions still works.
// Metadata shared between snapshots is read only once per listing/refresh.

// sizeColumn preserves the right edge, truncating only the name when necessary.

// hashSizeColumn shares column widths across every row, including directories.

func displayCount(count int) string {
	if count == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", count)
}

func filesCount(files []sessionFile, current string) int {
	count := 0
	for _, f := range files {
		if current == "" || f.relative == current || strings.HasPrefix(f.relative, current+"/") {
			count++
		}
	}
	return count
}
