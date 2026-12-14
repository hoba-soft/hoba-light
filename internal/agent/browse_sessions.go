package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"gopkg.in/yaml.v3"
)

// The local listing has a YAML header followed by the derived file list.
// Decode only the header so the initial screen never needs the list.
func (s *Agent) browseCachedHeader(id string) (Reference, bool) {
	var ref Reference
	if s.cacheDir == "" {
		return ref, false
	}
	f, err := os.Open(filepath.Join(s.cacheDir, id+".yaml"))
	if err != nil {
		return ref, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), diffMetadataLimit)
	var header strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "files:") {
			break
		}
		if header.Len()+len(line)+1 > diffMetadataLimit {
			return ref, false
		}
		header.WriteString(line)
		header.WriteByte('\n')
	}
	if scanner.Err() != nil || yaml.Unmarshal([]byte(header.String()), &ref) != nil || ref.Session != id || ref.Format > referenceFormat {
		return ref, false
	}
	_, err = time.Parse(time.RFC3339Nano, ref.Started)
	return ref, err == nil
}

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
		ok := headerOK
		if !ok {
			ref, ok = s.browseCachedHeader(id)
		}
		if !ok || (len(onSession) != 0 && !headerOK) {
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
	session, files, err := s.filesWithReference(ref.Session, cached, ok)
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
