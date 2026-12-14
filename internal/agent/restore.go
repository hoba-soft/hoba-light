package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hoba-soft/hoba-light/internal/atomicfile"
	"github.com/hoba-soft/hoba-light/internal/model"
)

const (
	restoreDirectory = "hobalight_restore"
	maxRestoreIssues = 20
)

type restoreIssue struct {
	Path   string `json:"path"`
	Error  string `json:"error"`
	FileID string `json:"file_id,omitempty"`
}

type restoreResult struct {
	destination string
	target      string
	count       int
	failed      int
	failures    []restoreIssue
}
type restoreItem struct {
	id       string
	file     File
	relative string
	err      error
}

func (s *Agent) restore(prefix, dest, selected string) error {
	return s.restoreTo(prefix, dest, selected, os.Stdout)
}
func (s *Agent) restoreTo(prefix, dest, selected string, output io.Writer) error {
	id, err := s.resolve(prefix, 'S')
	if err != nil {
		return err
	}
	_, err = s.restoreResolved(id, selected, dest, output)
	return err
}

// Preserve independent errors (including failed cleanup) when a restore is
// interrupted. Password prompt errors already wrap their cancellation cause.
func restoreError(ctx context.Context, err error) error {
	canceled := ctx.Err()
	if canceled == nil || errors.Is(err, canceled) {
		return err
	}
	if err == nil {
		return canceled
	}
	return errors.Join(canceled, err)
}

// Plan from original metadata, preserving failures so intact files remain recoverable.
func (s *Agent) restoreItems(ctx context.Context, id, selected, selectedFileID string) ([]restoreItem, error) {
	if validID(id, 'F') {
		if selected != "" {
			return nil, errors.New("a file hash does not accept a session path")
		}
		var file File
		if err := s.read(id, 'F', &file); err != nil {
			return nil, err
		}
		name := path.Base(file.Path)
		if !model.ValidRelative(name) {
			return nil, errors.New("invalid original file name")
		}
		return []restoreItem{{id: id, file: file, relative: name}}, nil
	}
	var session Session
	if err := s.read(id, 'S', &session); err != nil {
		return nil, err
	}
	if len(session.Files) == 0 && session.CompletionStatus() != sessionCompleted {
		return nil, errors.New("backup session ended with errors and contains no files to restore")
	}
	// A resolved file selection has an object ID. Validate it against
	// the session before reading just that file's authoritative metadata.
	if selectedFileID != "" {
		found := false
		for _, fileID := range session.Files {
			if fileID == selectedFileID {
				found = true
				break
			}
		}
		if !found || selected == "" {
			return nil, errors.New("selected file is not part of this session")
		}
		session.Files = []string{selectedFileID}
	}
	items := make([]restoreItem, 0, len(session.Files))
	for i, fileID := range session.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i > 0 && i%64 == 0 {
			s.report("Restore", i, -1, selected)
		}
		item := restoreItem{id: fileID}
		item.err = s.read(fileID, 'F', &item.file)
		if ctx.Err() != nil {
			return nil, restoreError(ctx, item.err)
		}
		if item.err == nil {
			item.relative, item.err = session.SessionPath(item.file.Path)
			if selectedFileID != "" && item.err == nil && item.relative != selected {
				return nil, errors.New("selected file path does not match its metadata")
			}
			if item.err == nil && selected != "" && item.relative != selected && !strings.HasPrefix(item.relative, selected+"/") {
				continue
			}
		}
		items = append(items, item)
	}
	if selected != "" && len(items) == 0 {
		return nil, errors.New("path not found in session")
	}
	return items, nil
}

func restoreDestination(id, destination string) (string, error) {
	if destination == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		destination = filepath.Join(cwd, restoreDirectory, id[:8])
		if err := safeParents(cwd, destination); err != nil {
			return "", err
		}
		return destination, nil
	}
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return "", err
	}
	return canonical(absolute), nil
}

// Restore resolves selection, destination layout, conflict handling and progress.
func (s *Agent) restoreResolved(id, selected, destination string, output io.Writer) (restoreResult, error) {
	return s.restoreResolvedSelection(id, selected, destination, "", output)
}

func (s *Agent) restoreResolvedSelection(id, selected, destination, selectedFileID string, output io.Writer) (restoreResult, error) {
	return s.restoreWithContext(s.client.Context, id, selected, destination, selectedFileID, output)
}

func (s *Agent) restoreWithContext(ctx context.Context, id, selected, destination, selectedFileID string, output io.Writer) (restoreResult, error) {
	var result restoreResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	selected, err := model.UserRelative(selected)
	if err != nil {
		return result, errors.New("restore path must be relative to the session directory")
	}
	s.report("Restore", 0, -1, selected)
	items, err := s.restoreItems(ctx, id, selected, selectedFileID)
	if err := restoreError(ctx, err); err != nil {
		return result, err
	}
	result.destination, err = restoreDestination(id, destination)
	if err != nil {
		return result, err
	}
	fmt.Fprintf(output, "Restoring to: %s\n", displayText(result.destination))
	var firstError error
	s.report("Restore", 0, len(items), result.destination)
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if item.err == nil {
			item.err = s.restoreFileWithContext(ctx, item.file, result.destination, item.relative)
		}
		if item.err != nil {
			if ctx.Err() != nil {
				return result, restoreError(ctx, item.err)
			}
			result.failed++
			if len(result.failures) < maxRestoreIssues {
				result.failures = append(result.failures, restoreIssue{Path: item.relative, Error: item.err.Error(), FileID: item.id})
			}
			if firstError == nil {
				firstError = item.err
			}
			fmt.Fprintf(output, "Error %.8s F %s: %v\n", item.id, displayText(item.relative), item.err)
		} else {
			result.count++
			result.target = filepath.Join(result.destination, filepath.FromSlash(item.relative))
			chunks := item.file.ContentChunks()
			if len(chunks) == 1 {
				fmt.Fprintf(output, "Restored %s F  %s B  %s\n", item.id[:8], chunks[0].Blob[:8], item.relative)
			} else {
				fmt.Fprintf(output, "Restored %s F  %d chunks  %s\n", item.id[:8], len(chunks), item.relative)
			}
		}
		s.report("Restore", i+1, len(items), item.relative)
	}
	label := "Session"
	if validID(id, 'F') {
		label = "File"
	}
	fmt.Fprintf(output, "%s %s %c: restored %d files\n", label, id[:8], id[64], result.count)
	if result.failed > 0 {
		return result, fmt.Errorf("restore incomplete: %d files failed: %w", result.failed, firstError)
	}
	return result, nil
}

// restoreFile writes one file below dest without replacing anything that exists.
func (s *Agent) restoreFile(f File, dest, rel string) error {
	return s.restoreFileWithContext(context.Background(), f, dest, rel)
}

func (s *Agent) restoreFileWithContext(ctx context.Context, f File, dest, rel string) error {
	if f.Error != "" {
		return fmt.Errorf("file was not backed up: %s", f.Error)
	}
	if f.Size < 0 {
		return errors.New("invalid file size in metadata")
	}
	native, err := nativeRelative(rel)
	if err != nil {
		return err
	}
	target := filepath.Join(dest, native)
	if !within(dest, target) {
		return errors.New("unsafe restore path")
	}
	if err = safeParents(dest, filepath.Dir(target)); err != nil {
		return err
	}
	if err := f.ValidateContent(); err != nil {
		return err
	}
	modified, err := time.Parse(time.RFC3339Nano, f.Modified)
	if err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if err == nil {
		return matchRestoredFile(ctx, target, info, f, modified)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	input, err := s.openContent(ctx, f)
	if err != nil {
		return err
	}
	defer input.Close()
	err = publishRestoredFile(ctx, input, target, f.Size, modified)
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	// Another restore published first. An identical winner is a successful
	// retry, but a conflicting file must remain untouched.
	info, err = os.Lstat(target)
	if err != nil {
		return err
	}
	return matchRestoredFile(ctx, target, info, f, modified)
}

func matchRestoredFile(ctx context.Context, target string, info os.FileInfo, f File, modified time.Time) error {
	if !info.Mode().IsRegular() {
		return errors.New("restored path is not a regular file")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	input, opened, err := openRegularFile(target)
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		err = errors.New("restored path changed before inspection")
	} else {
		err = matchFileChunks(restoreReader{ctx, input}, f)
	}
	if err := errors.Join(err, input.Close()); err != nil {
		return err
	}
	if opened.Size() != f.Size {
		return errors.New("file metadata size does not match restored content")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) || opened.Size() != current.Size() || !opened.ModTime().Equal(current.ModTime()) {
		return errors.New("restored path changed during inspection")
	}
	if current.ModTime().Equal(modified) {
		return nil
	}
	return os.Chtimes(target, modified, modified)
}

type restoreReader struct {
	ctx   context.Context
	input io.Reader
}

func (r restoreReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}

func publishRestoredFile(ctx context.Context, input io.Reader, target string, size int64, modified time.Time) error {
	stage, err := os.CreateTemp(filepath.Dir(target), ".hobalight-restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())

	written, err := io.Copy(stage, restoreReader{ctx, input})
	if err == nil && written != size {
		err = errors.New("restored size does not match file metadata")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = stage.Sync()
	}
	if err = errors.Join(restoreError(ctx, err), stage.Close()); err != nil {
		return err
	}
	if err = os.Chtimes(stage.Name(), modified, modified); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = atomicfile.PublishNew(stage.Name(), target)
	if errors.Is(err, syscall.ENOTSUP) {
		return copyRestoredFile(ctx, stage.Name(), target, size, modified)
	}
	return err
}

func safeParents(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	current := root
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(current, 0700); err == nil {
				continue
			} else if !errors.Is(err, os.ErrExist) {
				return err
			}
			// Another writer created it. Recheck its type before using it.
			info, err = os.Lstat(current)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("restore parent is not a real directory")
		}
	}
	return nil
}

func matchFileChunks(input io.Reader, f File) error {
	for _, chunk := range f.ContentChunks() {
		h := sha256.New()
		n, err := io.CopyN(h, input, chunk.Size)
		if err != nil && err != io.EOF {
			return err
		}
		if n != chunk.Size || hex.EncodeToString(h.Sum(nil)) != chunk.Blob[:64] {
			return errors.New("restored file exists with different content; it has changed, move or remove it before restoring again")
		}
	}
	var tail [1]byte
	n, err := input.Read(tail[:])
	if n != 0 {
		return errors.New("restored file exists with different content; it has changed, move or remove it before restoring again")
	}
	if err != io.EOF {
		return err
	}
	return nil
}
