package agent

import (
	"errors"
	"os"
	"path"
	"strings"
)

// Look up only direct children, even when other sessions share this path.
func (s *Agent) readBrowseCache(ref Reference, dir string) (*browsePage, error) {
	db, err := s.openIndex()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT p.name,e.oid IS NULL,coalesce(o.hash,'') FROM sessions s
 CROSS JOIN paths p CROSS JOIN entries e ON e.sid=s.sid AND e.pid=p.pid
 LEFT JOIN objects o ON o.oid=e.oid
 WHERE s.hash=? AND s.count>=0 AND p.parent=? ORDER BY e.oid IS NOT NULL,p.name`, ref.Session, dir)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &browsePage{title: dir, dir: dir, session: &ref, baseRows: []browseRow{}}
	for rows.Next() {
		var name, id string
		var folder bool
		if err := rows.Scan(&name, &folder, &id); err != nil {
			return nil, err
		}
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			return nil, errors.New("invalid cached name")
		}
		full := path.Join(dir, name)
		row := browseRow{label: name}
		if folder {
			row.label += "/"
			row.directory = full
		} else {
			if !validID(id, 'F') {
				return nil, errors.New("invalid cached object")
			}
			row.file = full
			row.version = &browseVersion{ref: ref, id: id, path: full}
		}
		page.baseRows = append(page.baseRows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.baseRows) == 0 {
		var count int
		if dir != "" || db.QueryRow("SELECT count FROM sessions WHERE hash=?", ref.Session).Scan(&count) != nil || count != 0 {
			return nil, os.ErrNotExist
		}
	}
	return page, nil
}
func (s *Agent) browseSessionPage(ref Reference, dir string) (*browsePage, error) {
	if page, err := s.readBrowseCache(ref, dir); err == nil {
		return page, nil
	}
	listing, err := s.buildReference(ref.Session)
	if err != nil {
		return nil, err
	}
	if page, err := s.readBrowseCache(ref, dir); err == nil {
		return page, nil
	}
	tree := newBrowseTree()
	files := make([]browseFile, 0, len(*listing.Files))
	for _, f := range *listing.Files {
		files = append(files, browseFile{version: browseVersion{ref: ref, id: f.ID, path: f.Path}})
	}
	tree.add(files, false)
	return &browsePage{title: dir, dir: dir, tree: tree, session: &ref}, nil
}
