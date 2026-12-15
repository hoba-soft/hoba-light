package model

import (
	"errors"
	"path"
	"path/filepath"
	"strings"
)

const SourcesDirectory = "Configured sources"

// SessionPath maps the original path into the restore tree. Combined sessions
// use separate namespaces for Unix paths, Windows drives and network shares.
func (s Session) SessionPath(original string) (string, error) {
	if len(s.Sources) != 0 {
		return TreePath(original)
	}
	prefix := strings.TrimRight(s.Directory, "/") + "/"
	if !strings.HasPrefix(original, prefix) {
		return "", errors.New("file is outside session directory")
	}
	return checkedSessionPath(strings.TrimPrefix(original, prefix))
}

// TreePath names a file by its original absolute path across sessions.
func TreePath(original string) (string, error) {
	var name string
	switch {
	case strings.HasPrefix(original, "//"):
		name = "unc/" + strings.TrimPrefix(original, "//")
	case strings.HasPrefix(original, "/"):
		name = "root" + original
	case len(original) > 3 && driveLetter(original[0]) && original[1:3] == ":/":
		name = "drive/" + strings.ToUpper(original[:1]) + original[2:]
	default:
		return "", errors.New("file path is not absolute")
	}
	return checkedSessionPath(name)
}

func checkedSessionPath(name string) (string, error) {
	if !ValidRelative(name) {
		return "", errors.New("unsafe relative path")
	}
	return name, nil
}

func driveLetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// OriginalPath reverses a session-relative file path or directory selection.
func (s Session) OriginalPath(relative string) (string, bool) {
	if len(s.Sources) == 0 {
		return strings.TrimRight(s.Directory, "/") + "/" + relative, true
	}
	switch {
	case relative == "root":
		return "/", true
	case strings.HasPrefix(relative, "root/"):
		return relative[len("root"):], true
	case strings.HasPrefix(relative, "unc/"):
		return "//" + relative[len("unc/"):], true
	case strings.HasPrefix(relative, "drive/"):
		volume, tail, _ := strings.Cut(relative[len("drive/"):], "/")
		if len(volume) == 1 && driveLetter(volume[0]) {
			return volume + ":/" + tail, true
		}
	}
	return "", false
}

// ValidRelative checks slash-separated session paths. Colons and backslashes
// are ordinary Unix filename characters, even in archives read on Windows.
func ValidRelative(name string) bool {
	if name == "" || strings.ContainsRune(name, 0) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// UserRelative normalizes a local selection. Empty and "." select the whole session.
func UserRelative(name string) (string, error) {
	name = filepath.ToSlash(name)
	// Reject roots before trimming so "/" cannot select the whole session.
	if strings.HasPrefix(name, "/") || filepath.VolumeName(name) != "" {
		return "", errors.New("path must be relative to the session directory")
	}
	name = strings.TrimRight(name, "/")
	if name == "" || name == "." {
		return "", nil
	}
	if !ValidRelative(name) {
		return "", errors.New("path must be relative to the session directory")
	}
	return name, nil
}

// HistoryPath normalizes absolute source paths, including Windows paths on Unix.
func HistoryPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", errors.New("invalid file path")
	}
	drive := len(name) >= 3 && driveLetter(name[0]) && name[1] == ':' && (name[2] == '/' || name[2] == '\\')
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
