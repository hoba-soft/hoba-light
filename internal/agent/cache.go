package agent

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
)

func cacheDirectory(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "sessions")
}

func (s *Agent) cacheSession(id string, session Session) {
	if s.cacheDir == "" {
		return
	}
	ref, err := s.referenceFromSession(id, session)
	if err == nil {
		err = s.saveListing(ref, session)
	}
	if err != nil {
		s.logger.Printf("session cache %s: %v; run refresh to rebuild", id, err)
	}
}

// Take the cache inventory first. Never prune a session published while
// fetching the authoritative inventory.
func (s *Agent) refresh(out io.Writer) error {
	existing, err := s.indexedIDs()
	if err != nil {
		return err
	}
	ids, err := s.client.Sessions()
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(ids))
	refreshed, unchanged, failed := 0, 0, 0
	var failures []error
	s.sessionListings = nil
	for _, id := range ids {
		live[id] = true
		var session Session
		var ref Reference
		err = s.read(id, 'S', &session)
		if err == nil {
			ref, err = s.makeReference(id, session, false)
		}
		old, ok := s.cachedReference(id)
		if err == nil {
			err = s.saveListing(ref, session)
		}
		if err != nil {
			failed++
			failures = append(failures, fmt.Errorf("session %s: %w", id, err))
		} else if ok && reflect.DeepEqual(ref, old) {
			unchanged++
		} else {
			refreshed++
		}
	}
	var stale []string
	for _, id := range existing {
		if !live[id] {
			stale = append(stale, id)
		}
	}
	failures = append(failures, s.pruneIndex(stale))
	_, err = fmt.Fprintf(out, "Sessions: %d refreshed, %d unchanged, %d failed\n", refreshed, unchanged, failed)
	return errors.Join(append(failures, err)...)
}
