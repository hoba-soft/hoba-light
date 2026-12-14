package agent

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/rpc"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

// Failed companions retain known metadata and include the error in their identity.
func (s *Agent) failedIdentity(ident Identity, cause error) (string, error) {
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
	s.rememberFile(id, ident)
	return id, cause
}

// Successful companions are found directly from path and metadata, without sessions.

type backupInput struct {
	io.Reader
	close func() error
	check func() error
}

// Verified blobs are immutable. Never share checks across sources (which can
// use different encryption profiles), or trust a publication without reading it.
type sourceBlobs struct {
	*Agent
	mu            sync.Mutex
	verified      map[string]bool
	cacheDisabled bool
}

func (s *sourceBlobs) reusable(id string) error {
	s.mu.Lock()
	disabled := s.cacheDisabled
	ok := s.verified[id]
	s.mu.Unlock()
	if disabled {
		return s.checkReusableBlob(id)
	}
	if ok {
		return s.client.Context.Err()
	}
	if err := s.checkReusableBlob(id); err != nil {
		return err
	}
	s.mu.Lock()
	if s.cacheDisabled {
		// This read may predate a failed conflict check.
		s.mu.Unlock()
		return s.checkReusableBlob(id)
	}
	if s.verified == nil {
		s.verified = make(map[string]bool)
	} else if len(s.verified) >= 4096 {
		clear(s.verified)
	}
	s.verified[id] = true
	s.mu.Unlock()
	return nil
}

func (s *sourceBlobs) backupStream(ident Identity, writes *backupFileWrites, open func() (backupInput, error)) (id string, failure error) {
	ctx := s.client.Context
	if err := ctx.Err(); err != nil {
		return "", err
	}
	defer func() {
		if err := ctx.Err(); err != nil {
			id, failure = "", err
		} else if failure != nil {
			cause := failure
			id, failure = s.failedIdentity(ident, cause)
			if !isSourceFailure(cause) && id != "" {
				failure = cause
			}
		}
	}()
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
			if err := s.reusable(chunk.Blob); err != nil {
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
	input, err := open()
	if err != nil {
		return "", err
	}
	defer input.close()
	var chunks []model.Chunk
	var written int64
	source := contextInput{reader: input, ctx: ctx}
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
	if err := input.check(); err != nil {
		return "", err
	}
	if written != ident.Size {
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
func (s *sourceBlobs) backupChunk(input io.Reader, writes *backupFileWrites) (model.Chunk, error) {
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
	// This temporary ZIP is only read back for upload. Storage syncs the
	// destination before publishing it.
	if err = compressed.Close(); err != nil {
		return model.Chunk{}, err
	}
	blob := hex.EncodeToString(h.Sum(nil)) + "B"
	target := blob
	probeErr := s.reusable(target)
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
				// The store may have changed behind a verified read. Stop
				// trusting cached checks for the rest of this source.
				s.mu.Lock()
				s.cacheDisabled = true
				s.verified = nil
				s.mu.Unlock()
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

func (s *Agent) backupSource(dir string, summary *backupSummary, excludes []excludeRule, previous *backupRunFiles) (_ Session, resultErr error) {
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
	plugin, err := s.connectSource(ctx)
	if err != nil {
		return Session{}, err
	}
	defer func() {
		if err := ctx.Err(); err != nil {
			_ = plugin.Close()
			resultErr = err
		} else if err := plugin.Close(); resultErr == nil && err != nil {
			resultErr = fmt.Errorf("filesystem plugin exited: %w", err)
		}
	}()
	request := sourceplugin.ScanRequest{Source: abs, Storage: s.localRoot, State: []string{s.logRoot}}
	if s.cacheDir != "" {
		request.State = append(request.State, s.cacheDir)
	}
	for _, rule := range excludes {
		request.Exclude = append(request.Exclude, rule.Pattern())
	}
	root, err := plugin.Scan(request)
	if err != nil {
		return Session{}, err
	}
	if (!root.SingleFile && root.Directory != abs) || (root.SingleFile && root.Directory != filepath.Dir(abs)) {
		return Session{}, errors.New("filesystem plugin returned an invalid source root")
	}
	session := Session{Client: s.clientName, Version: Version(), Platform: Platform(), Directory: portable(root.Directory), Started: timestamp(startedAt), Files: []string{}}
	if root.SingleFile {
		session.Source = portable(abs)
	}
	var progressMu sync.Mutex
	completed, discovered, errorCount := 0, 0, 0
	added := map[string]bool{}
	var addedBytes int64
	scanning := true
	report := func(name string) {
		if s.progress != nil {
			s.progress(progressUpdate{
				operation: "Backup", done: completed, total: discovered, current: name,
				errors: errorCount, addedBytes: addedBytes, scanning: scanning,
			})
		}
	}
	fail := func(name string, err error) {
		msg := fmt.Sprintf("%s: %v", portable(name), err)
		session.Errors = append(session.Errors, msg)
		s.logger.Printf("error %s", msg)
	}
	scanFailure := func(name string, err error) {
		fail(name, err)
		progressMu.Lock()
		errorCount++
		report(name)
		progressMu.Unlock()
	}
	reportConflict := func(name string, directory bool) bool {
		if earlier := previous.conflict(name, directory); earlier != "" {
			scanFailure(name, fmt.Errorf("source path changed during backup; conflicts with earlier saved path %q", earlier))
			return true
		}
		return false
	}
	type sourceFile struct {
		name   string
		entry  sourceplugin.Entry
		err    error
		result backupFileResult
	}
	var sources []*sourceFile
	workers := s.workers
	if workers < 1 {
		workers = defaultWorkers
	}
	available := sync.NewCond(&progressMu)
	next := 0
	var group sync.WaitGroup
	report(abs)
	blobs := &sourceBlobs{Agent: s}
	work := func() {
		for {
			progressMu.Lock()
			for next == len(sources) && scanning && ctx.Err() == nil {
				available.Wait()
			}
			if ctx.Err() != nil || next == len(sources) {
				progressMu.Unlock()
				return
			}
			file := sources[next]
			next++
			progressMu.Unlock()
			result := &file.result
			if saved, ok := previous.result(file.name); ok {
				*result = saved
			} else if file.err != nil {
				result.id, result.err = s.failedIdentity(file.entry.Metadata, sourceFailure(file.err))
			} else {
				result.id, result.err = blobs.backupStream(file.entry.Metadata, &result.writes, func() (backupInput, error) {
					input, err := plugin.Open(file.entry.ID)
					if err != nil {
						return backupInput{}, pluginReadError(err)
					}
					return backupInput{Reader: pluginFile{input}, close: input.Close, check: func() error {
						return pluginReadError(input.Check())
					}}, nil
				})
			}
			progressMu.Lock()
			completed++
			if result.err != nil {
				errorCount++
			}
			for id, size := range result.writes.added {
				if !added[id] {
					added[id] = true
					addedBytes += size
				}
			}
			report(file.name)
			progressMu.Unlock()
		}
	}
	enqueue := func(file *sourceFile) error {
		progressMu.Lock()
		sources = append(sources, file)
		if len(sources) <= workers {
			group.Go(work)
		}
		discovered++
		report(file.name)
		available.Signal()
		progressMu.Unlock()
		return ctx.Err()
	}
	err = scanPlugin(plugin, root, abs, reportConflict, scanFailure, func(name string, entry sourceplugin.Entry, err error) error {
		return enqueue(&sourceFile{name: name, entry: entry, err: err})
	})
	progressMu.Lock()
	scanning = false
	if err == nil {
		report(abs)
	}
	available.Broadcast()
	progressMu.Unlock()
	group.Wait()
	if err != nil {
		return Session{}, err
	}
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	if summary != nil {
		summary.processed = len(sources)
		summary.otherErrors = len(session.Errors)
		summary.addedBytes = addedBytes
	}
	// Preserve traversal order regardless of worker completion order.
	for _, file := range sources {
		result := file.result
		if previous != nil {
			previous.remember(file.name, result)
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
				summary.logicalBytes += file.entry.Metadata.Size
				if result.writes.newFile {
					summary.newFiles++
				}
			}
		}
		if result.err != nil {
			fail(file.name, result.err)
		}
		if result.id != "" {
			session.Files = append(session.Files, result.id)
			if result.err == nil {
				s.rememberFile(result.id, file.entry.Metadata)
			}
		}
	}
	session.Status = sessionCompleted
	if len(session.Errors) > 0 {
		session.Status = sessionCompletedWithErrors
	}
	for _, file := range sources {
		result := file.result
		if result.err != nil && (!isSourceFailure(result.err) || result.id == "") {
			session.Status = sessionFailed
		}
	}
	return session, nil
}

// scanPlugin consumes discovery batches while workers issue independent reads.
func scanPlugin(plugin *sourceplugin.Client, root sourceplugin.ScanRoot, abs string, conflict func(string, bool) bool, failure func(string, error), enqueue func(string, sourceplugin.Entry, error) error) error {
	var skipped string
	for {
		reply, err := plugin.Next()
		if err != nil {
			return err
		}
		for _, entry := range reply.Entries {
			if entry.Path != "." && !validRelative(entry.Path) {
				return fmt.Errorf("invalid path from filesystem plugin: %q", entry.Path)
			}
			name := filepath.Join(root.Directory, filepath.FromSlash(entry.Path))
			if !within(abs, name) || (entry.Path == "." && !entry.Directory) {
				return fmt.Errorf("path outside filesystem plugin source: %q", entry.Path)
			}
			if skipped != "" && within(skipped, name) {
				continue
			}
			if conflict(name, entry.Directory) {
				if entry.Directory {
					skipped = name
				}
				continue
			}
			if entry.Directory {
				if entry.Error != "" {
					failure(name, errors.New(entry.Error))
				}
				continue
			}
			entry.Metadata.Path = portable(name)
			var readErr error
			if entry.Error != "" {
				readErr = errors.New(entry.Error)
			}
			if err := enqueue(name, entry, readErr); err != nil {
				return err
			}
		}
		if reply.Error != "" {
			return errors.New(reply.Error)
		}
		if reply.Done {
			return nil
		}
	}
}

type pluginFile struct{ *sourceplugin.File }

func (f pluginFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	return n, pluginReadError(err)
}

// A disconnected plugin is a failed backup, not a per-file source error.
func pluginReadError(err error) error {
	var serverError rpc.ServerError
	if errors.As(err, &serverError) {
		return sourceFailure(err)
	}
	return err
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
	s.cacheSession(id, session)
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
