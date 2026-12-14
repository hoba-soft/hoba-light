package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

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
	sort.Slice(refs, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, refs[i].Started)
		b, _ := time.Parse(time.RFC3339Nano, refs[j].Started)
		if a.Equal(b) {
			return refs[i].Session < refs[j].Session
		}
		return a.After(b)
	})
	return filterSessionDates(refs, s.sessionDate)
}

type browseVersion struct {
	ref      Reference
	id, path string
}

type browseBatch struct {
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
	out := make(chan browseBatch)
	go func() {
		defer close(out)
		for _, ref := range refs {
			if ctx.Err() != nil {
				return
			}
			files, err := s.browseFiles(ref)
			select {
			case out <- browseBatch{files: files, err: err}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}
