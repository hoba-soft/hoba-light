package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The browse index is derived, local-only data. Each directory is independent:
// warm navigation never decodes the flat YAML listing or descendant pages.
const browseCacheFormat = 1

type browseCacheEntry struct {
	Name      string `json:"name"`
	Directory bool   `json:"directory,omitempty"`
	ID        string `json:"id,omitempty"`
}
type browseCachePage struct {
	Format    int                `json:"format"`
	Session   string             `json:"session"`
	Directory string             `json:"directory"`
	Entries   []browseCacheEntry `json:"entries"`
}

func (s *Agent) browseCachePath(id, dir string) string {
	return filepath.Join(s.cacheDir, "browse-v1", id, hash([]byte(dir))+".json")
}

func (s *Agent) readBrowseCache(ref Reference, dir string) (*browsePage, error) {
	if s.cacheDir == "" {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(s.browseCachePath(ref.Session, dir))
	if err != nil {
		return nil, err
	}
	var cached browseCachePage
	if json.Unmarshal(data, &cached) != nil || cached.Format != browseCacheFormat || cached.Session != ref.Session || cached.Directory != dir {
		return nil, errors.New("invalid browse cache header")
	}
	page := &browsePage{title: dir, dir: dir, session: &ref, baseRows: []browseRow{}}
	seen := map[string]bool{}
	for _, entry := range cached.Entries {
		if entry.Name == "" || entry.Name == "." || entry.Name == ".." || strings.Contains(entry.Name, "/") || seen[entry.Name] {
			return nil, errors.New("invalid browse cache entry")
		}
		seen[entry.Name] = true
		name := path.Join(dir, entry.Name)
		row := browseRow{label: entry.Name}
		if entry.Directory {
			if entry.ID != "" {
				return nil, errors.New("invalid browse directory")
			}
			row.label += "/"
			row.directory = name
		} else {
			if !validID(entry.ID, 'F') {
				return nil, errors.New("invalid browse file")
			}
			row.file = name
			row.version = &browseVersion{ref: ref, id: entry.ID, path: name}
		}
		page.baseRows = append(page.baseRows, row)
	}
	return page, nil
}

func (s *Agent) saveBrowseCache(ref Reference, tree *browseTree) error {
	if s.cacheDir == "" {
		return nil
	}
	root := filepath.Dir(s.browseCachePath(ref.Session, ""))
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	// Also persist empty sessions.
	if tree.dirs[""] == nil {
		tree.dirs[""] = map[string]browseRow{}
	}
	for dir, rows := range tree.dirs {
		if err := s.client.Context.Err(); err != nil {
			return err
		}
		cached := browseCachePage{Format: browseCacheFormat, Session: ref.Session, Directory: dir, Entries: []browseCacheEntry{}}
		for _, row := range rows {
			entry := browseCacheEntry{Name: strings.TrimSuffix(row.label, "/"), Directory: row.directory != ""}
			if !entry.Directory {
				entry.ID = tree.versions[row.file][0].id
			}
			cached.Entries = append(cached.Entries, entry)
		}
		slices.SortFunc(cached.Entries, func(a, b browseCacheEntry) int {
			if a.Directory != b.Directory {
				if a.Directory {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
		data, err := json.Marshal(cached)
		if err != nil {
			return err
		}
		temp, err := os.CreateTemp(root, ".page-*")
		if err != nil {
			return err
		}
		_, writeErr := temp.Write(data)
		err = errors.Join(writeErr, temp.Close())
		if err == nil {
			err = os.Rename(temp.Name(), s.browseCachePath(ref.Session, dir))
		}
		os.Remove(temp.Name())
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Agent) browseSessionPage(ref Reference, dir string) (*browsePage, error) {
	if page, err := s.readBrowseCache(ref, dir); err == nil {
		return page, nil
	}
	files, err := s.browseFiles(ref)
	if err != nil {
		return nil, err
	}
	tree := newBrowseTree()
	tree.add(files, false)
	if err := s.saveBrowseCache(ref, tree); err == nil {
		if page, err := s.readBrowseCache(ref, dir); err == nil {
			return page, nil
		}
	}
	// A read-only/unavailable local cache must not prevent browsing backups.
	return &browsePage{title: dir, dir: dir, tree: tree, session: &ref}, nil
}

type browseCacheHeader struct {
	Format    int       `json:"format"`
	Reference Reference `json:"reference"`
	Session   Session   `json:"session"`
}

func (s *Agent) browseSessionHeader(id string) (Reference, Session, bool) {
	if s.cacheDir == "" {
		return Reference{}, Session{}, false
	}
	data, err := os.ReadFile(filepath.Join(s.cacheDir, "browse-v1", id, "header.json"))
	var h browseCacheHeader
	if err != nil || json.Unmarshal(data, &h) != nil || h.Format != browseCacheFormat || h.Reference.Session != id || len(h.Session.Files) != 0 || h.Reference.Files != nil {
		return Reference{}, Session{}, false
	}
	return h.Reference, h.Session, true
}

func (s *Agent) saveBrowseHeader(ref Reference, session Session) {
	if s.cacheDir == "" {
		return
	}
	ref.Files = nil
	session.Files = nil
	data, err := json.Marshal(browseCacheHeader{Format: browseCacheFormat, Reference: ref, Session: session})
	if err != nil {
		return
	}
	root := filepath.Join(s.cacheDir, "browse-v1", ref.Session)
	if os.MkdirAll(root, 0700) != nil {
		return
	}
	temp, err := os.CreateTemp(root, ".header-*")
	if err != nil {
		return
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	err = errors.Join(err, temp.Close())
	if err == nil {
		_ = os.Rename(temp.Name(), filepath.Join(root, "header.json"))
	}
}
