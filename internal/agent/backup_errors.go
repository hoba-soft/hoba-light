package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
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

type sourceReader struct {
	io.Reader
	ctx context.Context
}

func (r sourceReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		err = sourceFailure(err)
	}
	return n, err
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
	s.cacheSession(id)
	return savedBackup{id, session}, cause
}
