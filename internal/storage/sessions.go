package storage

import (
	"errors"
)

type sessionFile struct {
	relative string
	id       string
	metadata File
}

func (s *Storage) sessionFiles(id string) (Session, []sessionFile, error) {
	var session Session
	if err := s.read(id, 'S', &session); err != nil {
		return session, nil, err
	}
	seen := map[string]bool{}
	files := make([]sessionFile, 0, len(session.Files))
	for _, fileID := range session.Files {
		var f File
		if err := s.read(fileID, 'F', &f); err != nil {
			return session, nil, err
		}
		rel, err := session.SessionPath(f.Path)
		if err != nil {
			return session, nil, err
		}
		if f.Size < 0 || seen[rel] {
			return session, nil, errors.New("invalid or duplicate file in session")
		}
		seen[rel] = true
		files = append(files, sessionFile{relative: rel, id: fileID, metadata: f})
	}
	return session, files, nil
}
