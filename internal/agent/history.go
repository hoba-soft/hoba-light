package agent

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
)

type fileVersion struct {
	id       string
	file     File
	sessions []searchMatch
	earliest time.Time
}

func (s *Agent) historyTarget(args []string) (string, error) {
	if len(args) == 1 {
		return model.HistoryPath(args[0])
	}
	if len(args) != 2 {
		return "", errors.New("usage: history <absolute-path> | history <session> <relative-file-path>")
	}
	id, err := s.resolve(args[0], 'S')
	if err != nil {
		return "", err
	}
	selected, err := model.UserRelative(args[1])
	if err != nil {
		return "", err
	}
	session, files, err := s.listingFiles(id)
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if file.relative == selected {
			original, ok := session.OriginalPath(file.relative)
			if !ok {
				return "", errors.New("invalid session listing path")
			}
			return model.HistoryPath(original)
		}
	}
	return "", errors.New("file not found in session")
}

// Sessions are roots even without derived references. Never read blob contents.
func (s *Agent) historyVersions(fullPath string) ([]fileVersion, error) {
	target, err := model.HistoryPath(fullPath)
	if err != nil {
		return nil, err
	}
	byID := map[string]*fileVersion{}
	metadata := map[string]File{}
	err = s.walkSessionObjects(func(id string, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !validID(id, 'S') {
			return nil
		}
		if s.sessionDate != "" {
			var header Session
			if err := s.read(id, 'S', &header); err != nil {
				return err
			}
			if match, err := matchesSessionDate(header.Started, s.sessionDate); err != nil {
				return err
			} else if !match {
				return nil
			}
		}
		session, files, err := s.listingFiles(id)
		if err != nil {
			return err
		}
		if match, err := matchesSessionDate(session.Started, s.sessionDate); err != nil {
			return err
		} else if !match {
			return nil
		}
		started, err := time.Parse(time.RFC3339Nano, session.Started)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, listed := range files {
			fid := listed.id
			if seen[fid] {
				continue
			}
			seen[fid] = true
			original, ok := session.OriginalPath(listed.relative)
			if !ok {
				return errors.New("invalid session listing path")
			}
			normalized, err := model.HistoryPath(original)
			if err != nil {
				return err
			}
			if normalized != target {
				continue
			}
			f, ok := metadata[fid]
			if !ok {
				if err := s.read(fid, 'F', &f); err != nil {
					return err
				}
				metadata[fid] = f
			}
			normalized, err = model.HistoryPath(f.Path)
			if err != nil {
				return err
			}
			if normalized != target {
				return errors.New("session listing path does not match file object")
			}
			rel, err := session.SessionPath(f.Path)
			if err != nil {
				return err
			}
			version := byID[fid]
			if version == nil {
				version = &fileVersion{id: fid, file: f}
				byID[fid] = version
			}
			version.sessions = append(version.sessions, searchMatch{ref: Reference{Session: id, Directory: session.Directory, Started: session.Started, Comment: session.Comment}, file: sessionFile{id: fid, relative: rel, metadata: f}})
			if version.earliest.IsZero() || started.Before(version.earliest) {
				version.earliest = started
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	versions := make([]fileVersion, 0, len(byID))
	for _, version := range byID {
		sort.Slice(version.sessions, func(i, j int) bool {
			a, _ := time.Parse(time.RFC3339Nano, version.sessions[i].ref.Started)
			b, _ := time.Parse(time.RFC3339Nano, version.sessions[j].ref.Started)
			if a.Equal(b) {
				return version.sessions[i].ref.Session < version.sessions[j].ref.Session
			}
			return a.After(b)
		})
		versions = append(versions, *version)
	}
	sort.Slice(versions, func(i, j int) bool {
		if versions[i].earliest.Equal(versions[j].earliest) {
			return versions[i].id < versions[j].id
		}
		return versions[i].earliest.After(versions[j].earliest)
	})
	return versions, nil
}

func (s *Agent) history(args []string, output io.Writer) error {
	target, err := s.historyTarget(args)
	if err != nil {
		return err
	}
	versions, err := s.historyVersions(target)
	if err != nil {
		return err
	}
	fmt.Fprintf(output, "History: %s\n", displayText(target))
	if len(versions) == 0 {
		fmt.Fprintln(output, "No file versions found.")
		return nil
	}
	for _, v := range versions {
		label := markedFileName(v.id[:8], v.file)
		fmt.Fprintf(output, "\n%s  First backed up: %s  %s  %s\n", label, v.earliest.In(time.Local).Format(time.RFC3339Nano), historySessionCount(len(v.sessions)), displaySize(v.file.Size))
		for _, m := range v.sessions {
			fmt.Fprintf(output, "  Session %s  %s  %s\n", m.ref.Session[:8], displayTimestamp(m.ref.Started), displayText(m.ref.Directory))
		}
	}
	return nil
}

func historySessionCount(count int) string {
	if count == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", count)
}
