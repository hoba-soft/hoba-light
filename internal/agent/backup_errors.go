package agent

import (
	"errors"
	"fmt"
)

const (
	sessionCompleted           = "completed"
	sessionCompletedWithErrors = "completed_with_errors"
	sessionFailed              = "failed"
)

// Only failures reading the source may produce a completed-with-errors session.
// All storage/encoding failures remain fatal, even when diagnostic metadata saves.
type sourceBackupError struct{ error }

func sourceFailure(err error) error { return &sourceBackupError{err} }
func isSourceFailure(err error) bool {
	var source *sourceBackupError
	return errors.As(err, &source)
}

// A failed report is best effort: storage may no longer accept any writes.
func (s *Agent) saveFailedBackup(session Session, cause error) (savedBackup, error) {
	s.logger.Printf("session failed: %v", cause)
	session.Status = sessionFailed
	session.Errors = append(session.Errors, cause.Error())
	data, err := encode(session)
	if err != nil {
		return savedBackup{}, errors.Join(cause, err)
	}
	id := hash(data) + "S"
	if err = s.put(id, data); err != nil {
		return savedBackup{}, errors.Join(cause, fmt.Errorf("save failed session: %w", err))
	}
	s.sessionListings = nil
	s.cacheSession(id, session)
	return savedBackup{id, session}, cause
}
