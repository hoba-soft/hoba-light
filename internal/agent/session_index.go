package agent

import (
	"errors"
	"fmt"
	"time"
)

func (s *Agent) buildReference(id string) (Reference, error) {
	var session Session
	if err := s.read(id, 'S', &session); err != nil {
		return Reference{}, err
	}
	return s.referenceFromSession(id, session)
}

func (s *Agent) referenceFromSession(id string, session Session) (Reference, error) {
	if _, err := time.Parse(time.RFC3339Nano, session.Started); err != nil {
		return Reference{}, fmt.Errorf("invalid session start time: %w", err)
	}
	listing := make([]ReferenceFile, 0, len(session.Files))
	seen := make(map[string]bool)
	for _, fileID := range session.Files {
		var file File
		if err := s.read(fileID, 'F', &file); err != nil {
			return Reference{}, err
		}
		rel, err := session.SessionPath(file.Path)
		if err != nil {
			return Reference{}, err
		}
		if file.Size < 0 || seen[rel] {
			return Reference{}, errors.New("invalid or duplicate file in session")
		}
		seen[rel] = true
		listing = append(listing, ReferenceFile{ID: fileID, Path: rel, Size: file.Size, Failed: file.Error != ""})
	}
	return Reference{Client: session.Client, Version: session.Version, Comment: session.Comment, Status: session.CompletionStatus(), Errors: session.Errors, Format: referenceFormat, Directory: session.Directory, Started: session.Started, Session: id, Files: &listing}, nil
}

// Refresh regenerates derived references only; immutable objects are never written.

// Never replace an unrelated file, including a symlink or a short-hash collision.
