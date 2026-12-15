package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/model"
)

// Delete only the session root and its derived references. GC handles file and
// blob objects later, retaining anything shared with another session.

func (s *Storage) deleteSessionLocked(prefix string, output io.Writer) error {
	id, err := s.resolve(prefix, 'S')
	if err != nil {
		return err
	}
	info, err := s.backend.Inspect(objectKey(id))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("session object is not a regular file")
	}
	if err := s.trashObject(id, "deleted"); err != nil {
		return err
	}
	fmt.Fprintf(output, "Deleted session %s\n", id[:8])
	return nil
}

// Only the session ID matters; newer reference fields may have other types.

// Replace a session root under the maintenance lock; shared file/blob objects
// remain untouched. Publish the replacement before retiring the original root.

func (s *Storage) deletePathLocked(prefix, selected, fileID string, output io.Writer) (string, error) {
	selected, err := model.UserRelative(selected)
	if err != nil {
		return "", err
	}
	id, err := s.resolve(prefix, 'S')
	if err != nil {
		return "", err
	}
	raw, err := s.backend.Read(objectKey(id))
	if err != nil {
		return "", err
	}
	if bytes.HasPrefix(raw, []byte("HE")) && !s.crypto.Enabled() {
		return "", errors.New("rewriting an encrypted session requires an active encryption profile")
	}
	session, files, err := s.sessionFiles(id)
	if err != nil {
		return "", err
	}
	kept := make([]string, 0, len(files))
	removed := 0
	for _, file := range files {
		if (fileID != "" && file.id == fileID) || (fileID == "" && (selected == "" || file.relative == selected || strings.HasPrefix(file.relative, selected+"/"))) {
			removed++
		} else {
			kept = append(kept, file.id)
		}
	}
	if removed == 0 {
		return "", errors.New("path not found in session")
	}
	session.Files = kept
	// Remove diagnostics belonging to the removed path; retain unrelated scan errors.
	absolute, withinSource := session.OriginalPath(selected)
	var retainedErrors []string
	for _, message := range session.Errors {
		if selected != "" && (!withinSource || !strings.HasPrefix(message, absolute+":") && !strings.HasPrefix(message, strings.TrimRight(absolute, "/")+"/")) {
			retainedErrors = append(retainedErrors, message)
		}
	}
	session.Errors = retainedErrors
	if session.Status != sessionFailed {
		session.Status = sessionCompleted
		if len(session.Errors) > 0 {
			session.Status = sessionCompletedWithErrors
		}
	}
	data, err := encode(session)
	if err != nil {
		return "", err
	}
	next := hash(data) + "S"
	if err := s.put(next, data); err != nil {
		return "", err
	}
	if err := s.trashObject(id, "replaced"); err != nil {
		return next, fmt.Errorf("replacement %s published; original %s could not be retired: %w", next[:8], id[:8], err)
	}
	fmt.Fprintf(output, "Updated session %s -> %s: removed %s\n", id[:8], next[:8], displayCount(removed))
	return next, nil
}
func (s *Storage) deleteSession(prefix string, output io.Writer) error {
	release, err := s.beginMaintenance("delete")
	if err != nil {
		return err
	}
	defer release()
	return s.deleteSessionLocked(prefix, output)
}
func (s *Storage) deletePath(prefix, selected string, output io.Writer) (string, error) {
	release, err := s.beginMaintenance("delete")
	if err != nil {
		return "", err
	}
	defer release()
	return s.deletePathLocked(prefix, selected, "", output)
}
