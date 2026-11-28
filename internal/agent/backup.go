package agent

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func identity(name string, info os.FileInfo) Identity {
	if info == nil {
		return Identity{Path: portable(name)}
	}
	return Identity{Path: portable(name), Size: info.Size(), Created: creationTime(name, info), Modified: timestamp(info.ModTime())}
}

// Failed companions retain known metadata and include the error in their identity.
func (s *Agent) failedFile(name string, info os.FileInfo, cause error) (string, error) {
	ident := identity(name, info)
	ident.Error = cause.Error()
	key, err := encode(ident)
	if err != nil {
		return "", fmt.Errorf("save failure metadata: %v: %w", cause, err)
	}
	data, err := encode(File{Identity: ident})
	if err != nil {
		return "", fmt.Errorf("save failure metadata: %v: %w", cause, err)
	}
	id := hash(key) + "F"
	if err := s.put(id, data); err != nil {
		return "", fmt.Errorf("save failure metadata: %v: %w", cause, err)
	}
	return id, cause
}

// Successful companions are found directly from path and metadata, without sessions.

func (s *Agent) backupFileTracked(name string, info os.FileInfo, writes *backupFileWrites) (id string, failure error) {
	ctx := s.client.Context
	if err := ctx.Err(); err != nil {
		return "", err
	}
	defer func() {
		if err := ctx.Err(); err != nil {
			id, failure = "", err
		} else if failure != nil {
			cause := failure
			id, failure = s.failedFile(name, info, cause)
			if !isSourceFailure(cause) && id != "" {
				failure = cause
			}
		}
	}()
	ident := identity(name, info)
	identityBytes, err := encode(ident)
	if err != nil {
		return "", err
	}
	id = hash(identityBytes) + "F"
	s.logger.Printf("scan path=%q identity=%s size=%d modified=%s", ident.Path, id, ident.Size, ident.Modified)
	var cached File
	if err := s.read(id, 'F', &cached); err == nil {
		intact := true
		for _, chunk := range cached.ContentChunks() {
			if err := s.checkReusableBlob(chunk.Blob); err != nil {
				intact = false
				break
			}
		}
		if intact {
			s.logger.Printf("reuse path=%q file=%s reason=unchanged_metadata", ident.Path, id)
			writes.reused = true
			return id, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.logger.Printf("reread path=%q file=%s reason=damaged_metadata error=%v", ident.Path, id, err)
	}
	writes.newFile = len(cached.ContentChunks()) == 0
	if err := ctx.Err(); err != nil {
		return "", err
	}
	input, opened, err := openRegularFile(name)
	if err != nil {
		return "", sourceFailure(err)
	}
	defer input.Close()
	if !sameSourceFile(info, opened) {
		return "", sourceFailure(errors.New("source file changed after scanning; retry backup"))
	}
	var chunks []model.Chunk
	var written int64
	source := sourceReader{Reader: input, ctx: ctx}
	emit := func(r io.Reader) error {
		chunk, err := s.backupChunk(r, writes)
		if err == nil {
			chunks = append(chunks, chunk)
			written += chunk.Size
		}
		return err
	}
	if len(cached.ContentChunks()) != 0 {
		for _, chunk := range cached.ContentChunks() {
			if err = emit(io.LimitReader(source, chunk.Size)); err != nil {
				break
			}
		}
	} else {
		err = splitContent(source, s.chunking, emit)
	}
	if err != nil {
		return "", err
	}
	after, err := input.Stat()
	if err != nil {
		return "", sourceFailure(err)
	}
	if written != ident.Size || !sameSourceFile(opened, after) {
		return "", sourceFailure(errors.New("source file changed while reading; retry backup"))
	}
	// If a legacy companion exists, keep its exact representation. New chunks
	// cannot replace immutable metadata with the same identity.
	file := File{Identity: ident, Chunks: chunks}
	if len(cached.ContentChunks()) != 0 {
		if !file.SameContentReferences(cached) {
			return "", errors.New("existing file metadata has different content references; run storage verify")
		}
		return id, nil
	}
	file.SealChunkManifest()
	metadata, err := encode(file)
	if err != nil {
		return "", err
	}
	if err = s.put(id, metadata); err != nil {
		return "", err
	}
	s.logger.Printf("backup path=%q file=%s chunks=%d", ident.Path, id, len(chunks))
	return id, nil
}

// Each chunk is staged on disk so whole-file mode also uses bounded memory.
func (s *Agent) backupChunk(input io.Reader, writes *backupFileWrites) (model.Chunk, error) {
	compressed, err := s.newBackupStage()
	if err != nil {
		return model.Chunk{}, err
	}
	defer os.Remove(compressed.Name())
	defer compressed.Close()
	zw := zip.NewWriter(compressed)
	entry, err := zw.Create("data")
	if err != nil {
		return model.Chunk{}, err
	}
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(entry, h), input)
	if err != nil {
		if closeErr := zw.Close(); closeErr != nil {
			return model.Chunk{}, fmt.Errorf("close blob after %v: %w", err, closeErr)
		}
		return model.Chunk{}, err
	}
	if err = zw.Close(); err != nil {
		return model.Chunk{}, err
	}
	if err = compressed.Sync(); err != nil {
		return model.Chunk{}, err
	}
	if err = compressed.Close(); err != nil {
		return model.Chunk{}, err
	}
	blob := hex.EncodeToString(h.Sum(nil)) + "B"
	target := blob
	probeErr := s.checkReusableBlob(target)
	if probeErr != nil && !errors.Is(probeErr, os.ErrNotExist) {
		return model.Chunk{}, fmt.Errorf("publish blob %s: %w", blob, probeErr)
	}
	// Backup only publishes missing blobs; repair is a separate operation.
	if probeErr != nil {
		var publishedSize int64
		publishedSize, err = s.createBackupStage(target, compressed.Name())
		if err != nil {
			if !errors.Is(err, os.ErrExist) {
				return model.Chunk{}, fmt.Errorf("publish blob %s: %w", blob, err)
			}
			if checkErr := s.checkReusableBlob(target); checkErr != nil {
				return model.Chunk{}, fmt.Errorf("publish blob %s: conflicting destination: %w", blob, checkErr)
			}
			writes.reused = true
		} else {
			writes.publications++
			writes.bytes += publishedSize
			if writes.added == nil {
				writes.added = map[string]int64{}
			}
			writes.added[blob] = publishedSize
		}
	} else {
		writes.reused = true
	}
	return model.Chunk{Blob: blob, Size: written}, nil
}

// Scanning and reading can be separated by other files and workers.
func sameSourceFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && before.Mode().IsRegular() && after.Mode().IsRegular() &&
		os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func (s *Agent) backup(dir string) (string, error) {
	return s.backupWithSummary(dir, nil)
}
func (s *Agent) backupWithSummary(dir string, summary *backupSummary) (string, error) {
	result, err := s.backupWithComment(dir, summary, "", s.excludes)
	return result.id, err
}

func (s *Agent) backupWithComment(dir string, summary *backupSummary, comment string, excludes []excludeRule) (savedBackup, error) {
	session, err := s.backupSource(dir, summary, excludes, nil)
	if err != nil {
		return savedBackup{}, err
	}
	session.Comment = comment
	return s.publishBackupSession(session)
}

type backupFileResult struct {
	writes backupFileWrites
	id     string
	err    error
}

// A source can change between scans of overlapping roots. Preserve the earlier
// tree and report later entries that cannot coexist with it in one snapshot.
type backupRunFiles struct {
	files       map[string]backupFileResult
	directories map[string]string // ancestor -> one captured descendant
}

func (r *backupRunFiles) remember(name string, result backupFileResult) {
	captured := portable(name)
	r.files[captured] = backupFileResult{id: result.id, err: result.err}
	if result.id == "" {
		return
	}
	for parent := filepath.Dir(name); parent != name; parent = filepath.Dir(parent) {
		key := portable(parent)
		if _, known := r.directories[key]; known {
			break
		}
		r.directories[key] = captured
		name = parent
	}
}

func (r *backupRunFiles) conflict(name string, directory bool) string {
	if r == nil {
		return ""
	}
	key := portable(name)
	if directory {
		if r.files[key].id != "" {
			return key
		}
	} else if descendant := r.directories[key]; descendant != "" {
		return descendant
	}
	for parent := filepath.Dir(name); parent != name; parent = filepath.Dir(parent) {
		key := portable(parent)
		if r.files[key].id != "" {
			return key
		}
		if _, known := r.directories[key]; known {
			break
		}
		name = parent
	}
	return ""
}

func (r *backupRunFiles) result(name string) (backupFileResult, bool) {
	if r == nil {
		return backupFileResult{}, false
	}
	result, ok := r.files[portable(name)]
	return result, ok
}

func (s *Agent) backupSource(dir string, summary *backupSummary, excludes []excludeRule, previous *backupRunFiles) (Session, error) {
	if err := s.crypto.CheckWrite(); err != nil {
		return Session{}, err
	}
	ctx := s.client.Context
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	startedAt := time.Now()
	if summary != nil {
		*summary = backupSummary{}
		defer func() { summary.elapsed = time.Since(startedAt) }()
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return Session{}, err
	}
	linkInfo, err := os.Lstat(abs)
	if err != nil {
		return Session{}, err
	}
	if linkInfo.Mode()&os.ModeSymlink != 0 {
		return Session{}, errors.New("backup source must not be a symlink")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return Session{}, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return Session{}, errors.New("backup source must be a directory or regular file")
	}
	root := abs
	if !info.IsDir() {
		root = filepath.Dir(abs)
	}
	inStorage, err := s.sourceExclusion(abs)
	if err != nil {
		return Session{}, err
	}
	session := Session{Version: Version(), Platform: Platform(), Directory: portable(root), Started: timestamp(startedAt), Files: []string{}}
	if !info.IsDir() {
		session.Source = portable(abs)
	}
	fail := func(name string, err error) {
		msg := fmt.Sprintf("%s: %v", portable(name), err)
		session.Errors = append(session.Errors, msg)
		s.logger.Printf("error %s", msg)
	}
	reportConflict := func(name string, directory bool) bool {
		if earlier := previous.conflict(name, directory); earlier != "" {
			fail(name, fmt.Errorf("source path changed during backup; conflicts with earlier saved path %q", earlier))
			return true
		}
		return false
	}
	type sourceFile struct {
		name string
		info os.FileInfo
		err  error
	}
	var sources []sourceFile
	s.report("Backup", 0, -1, abs)
	err = filepath.WalkDir(abs, func(name string, d os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if reportConflict(name, d != nil && d.IsDir()) {
				return nil
			}
			if d != nil && d.IsDir() {
				fail(name, walkErr)
			} else {
				sources = append(sources, sourceFile{name: name, err: walkErr})
			}
			return nil
		}
		if name != abs || !info.IsDir() {
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			if excluded(excludes, portable(rel), d.IsDir()) {
				s.logger.Printf("skip path=%q reason=excluded", portable(name))
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if inStorage(name, d) {
			s.logger.Printf("skip path=%q reason=storage-or-agent-state", portable(name))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if reportConflict(name, true) {
				return filepath.SkipDir
			}
			s.logger.Printf("directory path=%q", portable(name))
			return nil
		}
		info, err := os.Stat(name)
		if err != nil {
			if !reportConflict(name, false) {
				sources = append(sources, sourceFile{name: name, err: err})
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			s.logger.Printf("skip path=%q reason=not_regular_file", portable(name))
			return nil
		}
		if reportConflict(name, false) {
			return nil
		}
		sources = append(sources, sourceFile{name: name, info: info})
		s.report("Backup", len(sources), -1, name)
		return nil
	})
	if err != nil {
		return Session{}, err
	}
	current := abs
	if len(sources) > 0 {
		current = sources[0].name
	}
	s.reportBackup(0, len(sources), current, len(session.Errors), 0)
	results := make([]backupFileResult, len(sources))
	var progressMu sync.Mutex
	completed := 0
	added := map[string]bool{}
	var addedBytes int64
	errorCount := len(session.Errors)
	parallelFiles(ctx, len(sources), s.workers, func(i int) {
		file := sources[i]
		progressMu.Lock()
		s.reportBackup(completed, len(sources), file.name, errorCount, addedBytes)
		progressMu.Unlock()
		if saved, ok := previous.result(file.name); ok {
			results[i] = saved
			return
		}
		if file.err != nil {
			results[i].id, results[i].err = s.failedFile(file.name, file.info, sourceFailure(file.err))
		} else {
			results[i].id, results[i].err = s.backupFileTracked(file.name, file.info, &results[i].writes)
		}
	}, func(i, done int) {
		progressMu.Lock()
		completed = done
		if results[i].err != nil {
			errorCount++
		}
		for id, size := range results[i].writes.added {
			if !added[id] {
				added[id] = true
				addedBytes += size
			}
		}

		s.reportBackup(done, len(sources), sources[i].name, errorCount, addedBytes)
		progressMu.Unlock()
	})
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	if summary != nil {
		summary.processed = len(sources)
		summary.otherErrors = len(session.Errors)
		summary.addedBytes = addedBytes
	}
	// Preserve traversal order regardless of worker completion order.
	for i, result := range results {
		if previous != nil {
			previous.remember(sources[i].name, result)
		}
		if summary != nil {
			summary.writes += result.writes.publications
			summary.writtenBytes += result.writes.bytes
			if result.err != nil {
				summary.failed++
			} else {
				if result.writes.reused {
					summary.reused++
				}
				if sources[i].info != nil {
					summary.logicalBytes += sources[i].info.Size()
				}
				if result.writes.newFile {
					summary.newFiles++
				}
			}
		}
		if result.err != nil {
			fail(sources[i].name, result.err)
		}
		if result.id != "" {
			session.Files = append(session.Files, result.id)
		}
	}
	session.Status = sessionCompleted
	if len(session.Errors) > 0 {
		session.Status = sessionCompletedWithErrors
	}
	for _, result := range results {
		if result.err != nil && (!isSourceFailure(result.err) || result.id == "") {
			session.Status = sessionFailed
		}
	}
	return session, nil
}

type savedBackup struct {
	id      string
	session Session
}

func (s *Agent) publishBackupSession(session Session) (savedBackup, error) {
	if err := s.client.Context.Err(); err != nil {
		return savedBackup{}, err
	}
	data, err := encode(session)
	if err != nil {
		return savedBackup{}, err
	}
	id := hash(data) + "S"
	if err = s.put(id, data); err != nil {
		if canceled := s.client.Context.Err(); canceled != nil {
			return savedBackup{}, errors.Join(err, canceled)
		}
		return s.saveFailedBackup(session, fmt.Errorf("save session: %w", err))
	}

	s.sessionListings = nil
	s.cacheSession(id)
	s.logger.Printf("session=%s directory=%q files=%d errors=%d", id, session.Directory, len(session.Files), len(session.Errors))
	if session.Status == sessionFailed {
		return savedBackup{id, session}, fmt.Errorf("session failed: %d errors", len(session.Errors))
	}
	if session.Status == sessionCompletedWithErrors {
		return savedBackup{id, session}, &partialBackupError{fmt.Errorf("session incomplete: %d file errors", len(session.Errors))}
	}
	return savedBackup{id, session}, nil
}

// Reuse verifies contents, not just the existence of an opaque object path.
func (s *Agent) checkReusableBlob(id string) error {
	z, err := s.openArchive(id)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) != 1 {
		return errors.New("blob must contain exactly one file")
	}
	r, err := z.File[0].Open()
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, contextInput{ctx: s.client.Context, reader: r})
	err = errors.Join(err, r.Close())
	if err == nil && hex.EncodeToString(h.Sum(nil)) != id[:64] {
		return errors.New("blob checksum mismatch")
	}
	return err
}

// Keep disk compression/encryption and reuse checks interruptible as well as HTTP.
type contextInput struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextInput) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.reader.Read(p)
}
