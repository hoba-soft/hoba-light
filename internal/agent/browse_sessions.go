package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func (s *Agent) browseReferences(onSkipped func(error), onSession ...func(Reference, Session)) ([]Reference, error) {
	ids, err := s.client.Sessions()
	if err != nil {
		return nil, err
	}
	ctx := s.client.Context
	refs := make([]Reference, 0, len(ids))
	var lastSkipped error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !validID(id, 'S') {
			return nil, errors.New("invalid session ID from storage")
		}
		ref, session, headerOK := s.browseSessionHeader(id)
		if !headerOK {
			var err error
			session, err = s.scanDiffSession(ctx, id, func(string) error { return nil })
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				err = fmt.Errorf("session %.8s: %w", id, err)
				if onSkipped == nil || !errors.Is(err, objectcrypto.ErrKey) {
					return nil, err
				}
				onSkipped(err)
				lastSkipped = err
				continue
			}
			ref = Reference{Client: session.Client, Version: session.Version, Session: id, Directory: session.Directory, Started: session.Started, Status: session.CompletionStatus(), Comment: session.Comment}
			s.saveBrowseHeader(ref, session)
		}
		for _, visit := range onSession {
			visit(ref, session)
		}
		refs = append(refs, ref)
	}
	if len(refs) == 0 && lastSkipped != nil {
		return nil, lastSkipped
	}
	sortReferences(refs)
	return filterSessionDates(refs, s.sessionDate)
}

type browseVersion struct {
	ref      Reference
	id, path string
}

type browseBatch struct {
	ref   Reference
	files []browseFile
	err   error
}

type browseFile struct {
	treePath string
	version  browseVersion
}

func (s *Agent) browseFiles(ref Reference) ([]browseFile, error) {
	cached, ok := s.cachedReference(ref.Session)
	var session Session
	var headerOK bool
	if ok {
		_, session, headerOK = s.browseSessionHeader(ref.Session)
	}
	var files []sessionFile
	var err error
	if headerOK {
		files, _ = referenceFiles(cached)
	} else {
		session, files, err = s.filesWithReference(ref.Session, cached, ok)
	}
	if err != nil {
		return nil, err
	}
	result := make([]browseFile, 0, len(files))
	for _, file := range files {
		original, ok := session.OriginalPath(file.relative)
		if !ok {
			return nil, fmt.Errorf("invalid session path %q", file.relative)
		}
		name, err := model.TreePath(original)
		if err != nil {
			return nil, err
		}
		result = append(result, browseFile{treePath: name, version: browseVersion{ref: ref, id: file.id, path: file.relative}})
	}
	return result, nil
}

func (s *Agent) streamBrowseTree(ctx context.Context, refs []Reference) <-chan browseBatch {
	// Only foreground actions may read a password from the keyboard.
	client := *s.client
	client.Context = ctx
	worker := &Agent{client: &client, crypto: s.crypto.WithoutPrompt(), cacheDir: s.cacheDir, index: s.index, logger: s.logger}
	out := make(chan browseBatch)
	go func() {
		defer close(out)
		for _, ref := range refs {
			if ctx.Err() != nil {
				return
			}
			files, err := worker.browseFiles(ref)
			select {
			case out <- browseBatch{ref: ref, files: files, err: err}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func (b *browseUI) treeBatch(ctx context.Context, batch browseBatch, ok bool) {
	if !ok {
		b.updates, b.complete = nil, true
		if b.retryLocked {
			b.retryLocked = false
			b.retryTree(ctx)
		}
		return
	}
	b.loaded++
	switch {
	case errors.Is(batch.err, objectcrypto.ErrKey):
		b.locked = append(b.locked, batch.ref)
	case batch.err != nil:
		b.failed++
	default:
		b.treeRoot.tree.add(batch.files)
	}
}

// Retry only missing-key failures, once per return from the calendar.
func (b *browseUI) retryTree(ctx context.Context) {
	if len(b.locked) == 0 {
		return
	}
	tree := b.treeRoot.tree
	if tree.order == nil {
		tree.order = make(map[string]int, len(b.refs))
		for i, ref := range b.refs {
			tree.order[ref.Session] = i
		}
	}
	b.loaded -= len(b.locked)
	b.complete = false
	b.updates = b.agent.streamBrowseTree(ctx, b.locked)
	b.locked = nil
}
