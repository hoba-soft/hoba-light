//go:build !windows && !darwin && !linux

package sourceplugin

import "os"

// Unavailable creation times have a consistent YAML null representation.

func CreationTime(_ string, info os.FileInfo) *string { return nil }
