package storage

import (
	"fmt"
	"io"
	"time"
)

type gcPlan struct {
	reachable                 map[string]bool
	expired                   []retentionSession
	orphans                   []string
	retainedBytes, movedBytes int64
}

func (s *Storage) gcOptions(output io.Writer, dryRun, verbose bool) error {
	release, err := s.beginGC()
	if err != nil {
		return err
	}
	defer release()
	plan, err := s.planGC(time.Now())
	if err != nil {
		return fmt.Errorf("gc aborted before moving objects: %w", err)
	}
	return s.executeGC(plan, output, dryRun, verbose)
}

// Every session is a root, even without a derived reference. Validate even
// the branches scheduled for retirement before moving any objects.
func (s *Storage) planGC(now time.Time) (*gcPlan, error) {
	plan := &gcPlan{reachable: make(map[string]bool)}
	objects := make(map[string]bool)
	var order []string
	err := s.walkObjects(func(id string, err error) error {
		if err != nil {
			return err
		}
		objects[id] = true
		order = append(order, id)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Without retention, mark files immediately and discard each session.
	// Otherwise keep the roots only until the retention decision is known.
	var roots map[string]Session
	if s.retention.Enabled() {
		roots = make(map[string]Session)
	}
	files := make(map[string]bool) // referenced by at least one surviving root
	for _, id := range order {
		if id[64] != 'S' {
			continue
		}
		var session Session
		if err := s.read(id, 'S', &session); err != nil {
			return nil, fmt.Errorf("object %s: %w", id, err)
		}
		plan.reachable[id] = true
		for _, fid := range session.Files {
			if !validID(fid, 'F') {
				return nil, fmt.Errorf("object %s: invalid file reference %q", id, fid)
			}
			if !objects[fid] {
				return nil, fmt.Errorf("object %s references missing object %s", id, fid)
			}
			files[fid] = roots == nil
		}
		if roots != nil {
			roots[id] = session
		}
	}
	plan.expired, err = s.expiredSessions(roots, now)
	if err != nil {
		return nil, fmt.Errorf("retention: %w", err)
	}
	for _, session := range plan.expired {
		delete(plan.reachable, session.id)
		delete(roots, session.id)
	}
	for _, session := range roots {
		for _, fid := range session.Files {
			files[fid] = true
		}
	}
	for _, id := range order {
		keep, referenced := files[id]
		if !referenced {
			continue
		}
		var f File
		if err := s.read(id, 'F', &f); err != nil {
			return nil, fmt.Errorf("object %s: %w", id, err)
		}
		if keep {
			plan.reachable[id] = true
		}
		if f.Error != "" {
			continue
		}
		for _, chunk := range f.ContentChunks() {
			if !objects[chunk.Blob] {
				return nil, fmt.Errorf("object %s references missing object %s", id, chunk.Blob)
			}
			if keep {
				plan.reachable[chunk.Blob] = true
			}
		}
	}
	for _, id := range order {
		info, err := s.backend.Stat(objectKey(id))
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", id, err)
		}
		if plan.reachable[id] {
			plan.retainedBytes += info.Size()
			continue
		}
		plan.movedBytes += info.Size()
		if id[64] != 'S' {
			plan.orphans = append(plan.orphans, id)
		}
	}
	return plan, nil
}

func (s *Storage) executeGC(plan *gcPlan, output io.Writer, dryRun, verbose bool) error {
	moved := 0
	for _, session := range plan.expired {
		if dryRun {
			_, err := fmt.Fprintf(output, "Would delete session %s  %s  %q  retention\n", session.id, displayTimestamp(timestamp(session.started)), session.source)
			if err != nil {
				return err
			}
		} else {
			if err := s.trashObject(session.id, "deleted"); err != nil {
				return fmt.Errorf("gc retention stopped after moving %d objects: %w", moved, err)
			}
			if _, err := fmt.Fprintf(output, "Deleted session %s  retention\n", session.id); err != nil {
				return err
			}
		}
		moved++
	}
	for _, id := range plan.orphans {
		action := "Would trash"
		if !dryRun {
			if err := s.trashObject(id, "orphan"); err != nil {
				return fmt.Errorf("gc stopped after moving %d objects: %w", moved, err)
			}
			action = "Trashed"
		}
		moved++
		if verbose {
			if _, err := fmt.Fprintf(output, "%s %s  orphan\n", action, id); err != nil {
				return err
			}
		}
	}
	action := "moved to trash"
	if dryRun {
		action = "would move to trash"
	}
	if _, err := fmt.Fprintf(output, "Objects: %d retained (%s), %d %s (%s)\n", len(plan.reachable), displaySize(plan.retainedBytes), moved, action, displaySize(plan.movedBytes)); err != nil {
		return err
	}
	cleanup, err := s.expireTrashMode(time.Now(), plan.reachable, dryRun, verbose, output)
	if err != nil {
		return fmt.Errorf("trash cleanup stopped after deleting %d objects: %w", cleanup.objects, err)
	}
	action = "deleted"
	if dryRun {
		action = "would be deleted"
	}
	if _, err := fmt.Fprintf(output, "Trash: %d expired objects %s (%s)\n", cleanup.objects, action, displaySize(cleanup.bytes)); err != nil {
		return err
	}
	return nil
}
