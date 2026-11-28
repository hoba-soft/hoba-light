package agent

import (
	"sort"
	"strings"
)

type directoryEntry struct {
	count     int
	errors    int
	size      int64
	name      string
	directory bool
	file      *sessionFile
}

func directoryEntries(files []sessionFile, current string) []directoryEntry {
	byName := map[string]directoryEntry{}
	prefix := ""
	if current != "" {
		prefix = current + "/"
	}
	for i := range files {
		f := &files[i]
		if !strings.HasPrefix(f.relative, prefix) {
			continue
		}
		tail := strings.TrimPrefix(f.relative, prefix)
		name, _, directory := strings.Cut(tail, "/")
		previous := byName[name]
		byName[name] = directoryEntry{name: name, directory: directory, file: f, size: previous.size + f.metadata.Size, count: previous.count + 1, errors: previous.errors + fileErrors(f.metadata)}
	}
	return sortedDirectoryEntries(byName)
}
func sortedDirectoryEntries(byName map[string]directoryEntry) []directoryEntry {
	entries := make([]directoryEntry, 0, len(byName))
	for _, e := range byName {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].directory != entries[j].directory {
			return entries[i].directory
		}
		return entries[i].name < entries[j].name
	})
	return entries
}
