package storage

import (
	"fmt"
	"sort"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
)

type Retention = model.Retention

type retentionSession struct {
	id, source string
	started    time.Time
}

// Read authoritative roots, including sessions without a derived reference.
// Both rules retain independently; zero disables a rule.
func (s *Storage) expiredSessions(order []string, now time.Time) ([]retentionSession, error) {
	if err := s.retention.Validate(); err != nil {
		return nil, err
	}
	if !s.retention.Enabled() {
		return nil, nil
	}
	type groupKey struct {
		source, status string
	}
	groups := map[groupKey][]retentionSession{}
	candidates := map[string]retentionSession{}
	for _, id := range order {
		if !validID(id, 'S') {
			continue
		}
		var session Session
		if err := s.read(id, 'S', &session); err != nil {
			return nil, err
		}
		started, err := time.Parse(time.RFC3339Nano, session.Started)
		if err != nil {
			return nil, err
		}
		entry := retentionSession{id: id, source: session.Directory, started: started}
		keys := make(map[groupKey]bool, len(session.Sources))
		if len(session.Sources) == 0 {
			source := session.Source
			if source == "" {
				source = session.Directory
			}
			entry.source = source
			keys[groupKey{source: source, status: session.CompletionStatus()}] = true
		} else {
			for _, source := range session.Sources {
				switch source.Status {
				case sessionCompleted, sessionCompletedWithErrors, sessionFailed:
					keys[groupKey{source: source.Path, status: source.Status}] = true
				default:
					return nil, fmt.Errorf("retention session %s: invalid source status %q", id, source.Status)
				}
			}
		}
		for key := range keys {
			if _, err := historyPath(key.source); err != nil {
				return nil, fmt.Errorf("retention session %s: %w", id, err)
			}
			groups[key] = append(groups[key], entry)
		}
		candidates[id] = entry
	}
	cutoff := now.UTC().AddDate(0, 0, -s.retention.Days)
	for _, sessions := range groups {
		sort.Slice(sessions, func(i, j int) bool {
			if sessions[i].started.Equal(sessions[j].started) {
				return sessions[i].id > sessions[j].id
			}
			return sessions[i].started.After(sessions[j].started)
		})
		for index, session := range sessions {
			keepDays := s.retention.Days > 0 && !session.started.Before(cutoff)
			keepCount := s.retention.Sessions > 0 && index < s.retention.Sessions
			if keepDays || keepCount {
				delete(candidates, session.id)
			}
		}
	}
	expired := make([]retentionSession, 0, len(candidates))
	for _, entry := range candidates {
		expired = append(expired, entry)
	}
	sort.Slice(expired, func(i, j int) bool { return expired[i].id < expired[j].id })

	return expired, nil
}

// YAML's default integer decoder accepts fractional numeric values by coercion.
// Reject those and misspelled fields before a destructive policy can be applied.
