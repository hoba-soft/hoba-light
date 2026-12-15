package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/model"
)

type mcpPageArgs struct {
	Offset int `json:"offset,omitempty" jsonschema:"Zero-based offset"`
	Limit  int `json:"limit,omitempty" jsonschema:"Results per page. Defaults to 100, maximum 500"`
}

type mcpPage[T any] struct {
	Items      []T  `json:"items"`
	Total      int  `json:"total"`
	NextOffset *int `json:"next_offset,omitempty"`
}

func pageMCP[T any](items []T, args mcpPageArgs) (mcpPage[T], error) {
	if args.Offset < 0 || args.Limit < 0 || args.Limit > 500 {
		return mcpPage[T]{}, errors.New("offset must be non-negative and limit must be between 1 and 500 when set")
	}
	limit := args.Limit
	if limit == 0 {
		limit = 100
	}
	start := min(args.Offset, len(items))
	end := min(start+limit, len(items))
	page := mcpPage[T]{Items: append([]T{}, items[start:end]...), Total: len(items)}
	if end < len(items) {
		page.NextOffset = &end
	}
	return page, nil
}

type mcpSource struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type mcpSession struct {
	Client    string      `json:"client,omitempty"`
	Version   string      `json:"version,omitempty"`
	ID        string      `json:"id"`
	Started   string      `json:"started,omitempty"`
	Status    string      `json:"status,omitempty"`
	Directory string      `json:"directory,omitempty"`
	Comment   string      `json:"comment,omitempty"`
	Sources   []mcpSource `json:"sources,omitempty"`
	Errors    []string    `json:"errors,omitempty"`
	FileCount *int        `json:"file_count,omitempty"`
}

func describeMCPSession(id string, session Session) mcpSession {
	count := len(session.Files)
	out := mcpSession{
		Client: session.Client, Version: session.Version, ID: id, Started: session.Started, Status: session.CompletionStatus(),
		Directory: session.Directory, Comment: session.Comment, Errors: session.Errors, FileCount: &count,
	}
	for _, src := range session.Sources {
		out.Sources = append(out.Sources, mcpSource{Path: src.Path, Status: src.Status})
	}
	if len(out.Sources) == 0 && session.Directory != "" {
		source := session.Source
		if source == "" {
			source = session.Directory
		}
		out.Sources = []mcpSource{{Path: source, Status: out.Status}}
	}
	return out
}

type mcpSessionsArgs struct {
	mcpPageArgs
	Date string `json:"date,omitempty" jsonschema:"Local date formatted as YYYY-MM-DD"`
}

func doMCPDate(s *Agent, date string) error {
	if date != "" {
		if _, err := parseSessionDate(date); err != nil {
			return err
		}
	}
	s.sessionDate = date
	return nil
}

func listMCPSessions(_ context.Context, s *Agent, args mcpSessionsArgs) (mcpPage[mcpSession], error) {
	if err := doMCPDate(s, args.Date); err != nil {
		return mcpPage[mcpSession]{}, err
	}
	refs, err := s.browseReferences(nil)
	if err != nil {
		return mcpPage[mcpSession]{}, err
	}
	result := make([]mcpSession, 0, len(refs))
	for _, ref := range refs {
		result = append(result, mcpSession{
			Client: ref.Client, Version: ref.Version, ID: ref.Session, Started: ref.Started, Status: ref.Status, Directory: ref.Directory, Comment: ref.Comment,
		})
	}
	return pageMCP(result, args.mcpPageArgs)
}

type mcpListedFile struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	Failed    bool   `json:"failed"`
}

func describeMCPFile(file sessionFile) mcpListedFile {
	return mcpListedFile{ID: file.id, Path: file.relative, SizeBytes: file.metadata.Size, Failed: file.metadata.Error != ""}
}

type mcpFilesArgs struct {
	mcpPageArgs
	SessionID string `json:"session_id"`
	Path      string `json:"path,omitempty" jsonschema:"Optional session-relative path or directory"`
}

type mcpFilesResult struct {
	Session mcpSession             `json:"session"`
	Files   mcpPage[mcpListedFile] `json:"files"`
}

func listMCPFiles(_ context.Context, s *Agent, args mcpFilesArgs) (mcpFilesResult, error) {
	if args.SessionID == "" {
		return mcpFilesResult{}, errors.New("session_id is required")
	}
	selected, err := model.UserRelative(args.Path)
	if err != nil {
		return mcpFilesResult{}, err
	}
	id, err := s.resolve(args.SessionID, 'S')
	if err != nil {
		return mcpFilesResult{}, err
	}
	cache, ok := s.cachedReference(id)
	session, files, err := s.filesWithReference(id, cache, ok)
	if err != nil {
		return mcpFilesResult{}, err
	}
	list := make([]mcpListedFile, 0, len(files))
	for _, file := range files {
		if selected == "" || file.relative == selected || strings.HasPrefix(file.relative, selected+"/") {
			list = append(list, describeMCPFile(file))
		}
	}
	if selected != "" && len(list) == 0 {
		return mcpFilesResult{}, errors.New("path not found in session")
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	page, err := pageMCP(list, args.mcpPageArgs)
	return mcpFilesResult{Session: describeMCPSession(id, session), Files: page}, err
}

type mcpFindArgs struct {
	mcpPageArgs
	Query     string `json:"query"`
	SessionID string `json:"session_id,omitempty"`
	Directory string `json:"directory,omitempty" jsonschema:"Optional directory within the selected session"`
	Date      string `json:"date,omitempty" jsonschema:"Local date formatted as YYYY-MM-DD"`
}

type mcpSearchMatch struct {
	SessionID string         `json:"session_id"`
	Started   string         `json:"started"`
	Comment   string         `json:"comment,omitempty"`
	File      *mcpListedFile `json:"file,omitempty"`
}

func findMCPFiles(_ context.Context, s *Agent, args mcpFindArgs) (mcpPage[mcpSearchMatch], error) {
	if err := doMCPDate(s, args.Date); err != nil {
		return mcpPage[mcpSearchMatch]{}, err
	}
	dir, err := model.UserRelative(args.Directory)
	if err != nil {
		return mcpPage[mcpSearchMatch]{}, err
	}
	if dir != "" && args.SessionID == "" {
		return mcpPage[mcpSearchMatch]{}, errors.New("directory requires session_id")
	}
	matches, err := s.findFiles(args.Query, args.SessionID, dir)
	if err != nil {
		return mcpPage[mcpSearchMatch]{}, err
	}
	result := make([]mcpSearchMatch, 0, len(matches))
	for _, match := range matches {
		item := mcpSearchMatch{SessionID: match.ref.Session, Started: match.ref.Started, Comment: match.ref.Comment}
		if match.file.id != "" {
			file := describeMCPFile(match.file)
			item.File = &file
		}
		result = append(result, item)
	}
	return pageMCP(result, args.mcpPageArgs)
}

type mcpHistoryArgs struct {
	mcpPageArgs
	AbsolutePath string `json:"absolute_path,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	Path         string `json:"path,omitempty"`
	Date         string `json:"date,omitempty" jsonschema:"Local date formatted as YYYY-MM-DD"`
}

type mcpVersion struct {
	ID          string   `json:"id"`
	FirstBackup string   `json:"first_backup"`
	SizeBytes   int64    `json:"size_bytes"`
	Error       string   `json:"error,omitempty"`
	SessionIDs  []string `json:"session_ids"`
}

type mcpHistory struct {
	OriginalPath string              `json:"original_path"`
	Versions     mcpPage[mcpVersion] `json:"versions"`
}

func mcpFileHistory(_ context.Context, s *Agent, args mcpHistoryArgs) (mcpHistory, error) {
	if err := doMCPDate(s, args.Date); err != nil {
		return mcpHistory{}, err
	}
	var target []string
	switch {
	case args.AbsolutePath != "" && args.SessionID == "" && args.Path == "":
		target = []string{args.AbsolutePath}
	case args.AbsolutePath == "" && args.SessionID != "" && args.Path != "":
		target = []string{args.SessionID, args.Path}
	default:
		return mcpHistory{}, errors.New("specify absolute_path or both session_id and path")
	}
	original, err := s.historyTarget(target)
	if err != nil {
		return mcpHistory{}, err
	}
	versions, err := s.historyVersions(original)
	if err != nil {
		return mcpHistory{}, err
	}
	result := make([]mcpVersion, 0, len(versions))
	for _, v := range versions {
		item := mcpVersion{ID: v.id, FirstBackup: timestamp(v.earliest), SizeBytes: v.file.Size, Error: v.file.Error}
		for _, session := range v.sessions {
			item.SessionIDs = append(item.SessionIDs, session.ref.Session)
		}
		result = append(result, item)
	}
	page, err := pageMCP(result, args.mcpPageArgs)
	return mcpHistory{OriginalPath: original, Versions: page}, err
}

func mcpFileMetadata(s *Agent, fileID, sessionID, filePath string) (string, File, error) {
	if fileID != "" && sessionID == "" && filePath == "" {
		id, err := s.resolve(fileID, 'F')
		if err != nil {
			return "", File{}, err
		}
		file, err := s.diffReadFile(id)
		return id, file, err
	}
	if fileID != "" || sessionID == "" || filePath == "" {
		return "", File{}, errors.New("specify file_id or both session_id and path")
	}
	selected, err := model.UserRelative(filePath)
	if err != nil {
		return "", File{}, err
	}
	id, err := s.resolve(sessionID, 'S')
	if err != nil {
		return "", File{}, err
	}
	cache, ok := s.cachedReference(id)
	session, files, err := s.filesWithReference(id, cache, ok)
	if err != nil {
		return "", File{}, err
	}
	for _, listed := range files {
		if listed.relative != selected {
			continue
		}
		file, err := s.diffReadFile(listed.id)
		if err != nil {
			return "", File{}, err
		}
		actual, err := session.SessionPath(file.Path)
		if err != nil || actual != selected {
			return "", File{}, errors.New("session listing path does not match file metadata")
		}
		return listed.id, file, nil
	}
	return "", File{}, fmt.Errorf("file %q not found in session", selected)
}
