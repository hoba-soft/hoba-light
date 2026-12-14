package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func (s *Storage) trashObject(id, reason string) error {
	target, err := s.reserveTrash(id, reason)
	if err != nil {
		return err
	}
	if err := s.backend.Move(objectKey(id), target); err != nil {
		_ = s.backend.Remove(target)
		return fmt.Errorf("move %s to trash: %w", id, err)
	}
	return nil
}

func (s *Storage) reserveTrash(id, reason string) (string, error) {
	return s.backend.Reserve("trash", id+"-trashed-"+time.Now().UTC().Format(trashTimeFormat)+"-*."+reason)
}

const trashTimeFormat = "20060102T150405Z"
const defaultTrashRetentionDays = config.DefaultTrashRetentionDays

type trashCleanup struct {
	objects int
	bytes   int64
}

// Legacy names have no trustworthy removal date: start their retention period
// on first collection instead of using the original object's modification time.

func (s *Storage) expireTrashMode(now time.Time, reachable map[string]bool, dryRun, verbose bool, output io.Writer) (result trashCleanup, err error) {
	dir := "trash"
	entries, err := storageEntries(s.backend, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	days := s.retention.TrashDays
	if days < 1 {
		days = defaultTrashRetentionDays
	}
	cutoff := now.UTC().AddDate(0, 0, -days)
	keepBlobCopies := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) < 67 || !validObjectID(name[:65]) || name[65] != '-' || !entry.Type().IsRegular() {
			continue
		}
		tail := strings.TrimPrefix(name[66:], "trashed-")
		if !strings.HasPrefix(name[66:], "trashed-") {
			if dryRun {
				if verbose {
					if _, err := fmt.Fprintf(output, "Would start trash retention: %s\n", browserText(name)); err != nil {
						return result, err
					}
				}
				continue
			}
			target := name[:66] + "trashed-" + now.UTC().Format(trashTimeFormat) + "-" + name[66:]
			if err := s.backend.Move(path.Join(dir, name), path.Join(dir, target)); err != nil {
				return result, err
			}
			continue
		}
		if len(tail) < 17 || tail[16] != '-' {
			continue
		}
		date, err := time.Parse(trashTimeFormat, tail[:16])
		if err != nil || !date.Before(cutoff) {
			continue
		}
		id := name[:65]
		if id[64] == 'B' && reachable[id] {
			// Only inspect active blobs whose expiring trash copies may be needed for repair.
			keep, checked := keepBlobCopies[id]
			if !checked {
				if err := s.checkStoredRecovery(id, objectKey(id), nil); err != nil {
					keep = true
					if _, err := fmt.Fprintf(output, "Keeping trash copies of %s for repair: cannot verify active blob: %s\n", id, browserText(err.Error())); err != nil {
						return result, err
					}
				}
				keepBlobCopies[id] = keep
			}
			if keep {
				continue
			}
		}
		info, err := entry.Info()
		if err != nil {
			return result, err
		}
		if dryRun {
			result.bytes += info.Size()
			result.objects++
			if verbose {
				if _, err := fmt.Fprintf(output, "Would delete trash/%s\n", browserText(name)); err != nil {
					return result, err
				}
			}
			continue
		}
		if err := s.backend.Remove(path.Join(dir, name)); err != nil {
			return result, err
		}
		result.objects++
		result.bytes += info.Size()
		if verbose {
			if _, err := fmt.Fprintf(output, "Deleted trash/%s\n", browserText(name)); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}
func (s *Storage) expireTrash(now time.Time) (int, error) {
	result, err := s.expireTrashMode(now, nil, false, false, io.Discard)
	return result.objects, err
}
