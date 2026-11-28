package storage

import (
	"errors"
	"path"
	"strings"
)

// Interpret foreign Windows paths even when browsing a Windows backup on Unix.
func historyPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", errors.New("invalid file path")
	}
	drive := len(name) >= 3 && ((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) && name[1] == ':' && (name[2] == '/' || name[2] == '\\')
	unc := strings.HasPrefix(name, `\\`) || strings.HasPrefix(name, "//")
	if drive || unc {
		name = strings.ReplaceAll(name, `\`, "/")
	}
	if !drive && !strings.HasPrefix(name, "/") {
		return "", errors.New("history requires an absolute source path or a session and relative file path")
	}
	if drive {
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	if unc {
		return "//" + strings.TrimLeft(path.Clean(name), "/"), nil
	}
	return path.Clean(name), nil
}

// Sessions are roots even without derived references. Never read blob contents.
