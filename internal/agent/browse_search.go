package agent

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"github.com/mattn/go-runewidth"
)

// File object IDs include the original path, content references and metadata,
// matching the version identity used by history. Visit sessions oldest first
// so duplicates retain the first restore address, including across layouts.
func (s *Agent) browseSearch(ctx context.Context, refs []Reference, query string) (*browsePage, error) {
	query = strings.TrimSpace(query)
	result := &browsePage{title: "Find files", searchQuery: query, baseRows: []browseRow{}}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query == "" {
		return result, nil
	}
	ordered := slices.Clone(refs)
	started := make(map[string]time.Time, len(ordered))
	for _, ref := range ordered {
		at, err := time.Parse(time.RFC3339Nano, ref.Started)
		if err != nil {
			return nil, fmt.Errorf("session %.8s: %w", ref.Session, err)
		}
		started[ref.Session] = at
	}
	slices.SortFunc(ordered, func(a, b Reference) int {
		if order := started[a.Session].Compare(started[b.Session]); order != 0 {
			return order
		}
		return strings.Compare(a.Session, b.Session)
	})
	var lastSkipped error
	seen := map[string]bool{}
	for _, ref := range ordered {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := s.browseFiles(ref)
		if errors.Is(err, objectcrypto.ErrPrompt) {
			if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
				err = errors.Join(ctxErr, err)
			}
			return nil, fmt.Errorf("session %.8s: %w", ref.Session, err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, objectcrypto.ErrKey) {
			result.searchSkipped++
			lastSkipped = fmt.Errorf("session %.8s: %w", ref.Session, err)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("session %.8s: %w", ref.Session, err)
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			v := file.version
			if !browseMatches(path.Base(v.path), query) || seen[v.id] {
				continue
			}
			seen[v.id] = true
			result.baseRows = append(result.baseRows, browseRow{label: browseSearchLabel(v), version: &v})
		}
	}
	if lastSkipped != nil && result.searchSkipped == len(ordered) {
		return nil, fmt.Errorf("skipped all %d sessions: %w", result.searchSkipped, lastSkipped)
	}
	// Keep the usual newest-first display, but use each version's first date.
	slices.SortFunc(result.baseRows, func(a, b browseRow) int {
		if order := started[b.version.ref.Session].Compare(started[a.version.ref.Session]); order != 0 {
			return order
		}
		return strings.Compare(a.label, b.label)
	})
	result.refresh()
	return result, nil
}

func browseSearchLabel(v browseVersion) string {
	return sessionTime(v.ref) + "  " + browseSearchAddress(v)
}
func browseSearchAddress(v browseVersion) string {
	return fmt.Sprintf("%.8s/%s", v.ref.Session, v.path)
}
func browseSearchRow(v browseVersion, width int) string {
	date := sessionTime(v.ref)
	address := browseSearchAddress(v)
	available := width - runewidth.StringWidth(date) - 2
	if available < 12 {
		return displayPath(date+"  "+address, width)
	}
	return date + "  " + displayPath(address, available)
}
