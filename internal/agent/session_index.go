package agent

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (s *Agent) buildReference(id string) (Reference, error) {
	var session Session
	if err := s.read(id, 'S', &session); err != nil {
		return Reference{}, err
	}
	ref, err := s.referenceFromSession(id, session)
	if err == nil {
		if e := s.saveListing(ref, session); e != nil {
			s.logger.Printf("session cache: %v", e)
		}
	}
	return ref, err
}

func (s *Agent) referenceFromSession(id string, session Session) (Reference, error) {
	return s.makeReference(id, session, true)
}
func (s *Agent) makeReference(id string, session Session, reuse bool) (Reference, error) {
	if _, err := time.Parse(time.RFC3339Nano, session.Started); err != nil {
		return Reference{}, fmt.Errorf("invalid session start time: %w", err)
	}
	listing := make([]ReferenceFile, 0, len(session.Files))
	seen := make(map[string]bool)
	var lookup *sql.Stmt
	if reuse && s.cacheDir != "" {
		if db, err := s.openIndex(); err == nil {
			defer db.Close()
			lookup, _ = db.Prepare("SELECT original,size,failed FROM objects WHERE hash=?")
			if lookup != nil {
				defer lookup.Close()
			}
		}
	}
	for _, fileID := range session.Files {
		var f ReferenceFile
		pending, ok := s.pendingFiles.Load(fileID)
		if reuse && ok {
			f = pending.(ReferenceFile)
		} else if lookup != nil && lookup.QueryRow(fileID).Scan(&f.Path, &f.Size, &f.Failed) == nil {
			f.ID = fileID
		} else {
			var file File
			if err := s.read(fileID, 'F', &file); err != nil {
				return Reference{}, err
			}
			f = ReferenceFile{ID: fileID, Path: file.Path, Size: file.Size, Failed: file.Error != ""}
		}
		rel, err := session.SessionPath(f.Path)
		if err != nil {
			return Reference{}, err
		}
		if f.Size < 0 || seen[rel] {
			return Reference{}, errors.New("invalid or duplicate file in session")
		}
		seen[rel] = true
		f.Path = rel
		listing = append(listing, f)
	}
	ref := cacheHeader(id, session)
	ref.Files = &listing
	return ref, nil
}
