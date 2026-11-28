package storage

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

func newStore(t *testing.T, root string) *Storage {
	t.Helper()
	s, err := openStore(root)
	must(t, err)
	return s
}
func (s *Storage) object(id string) string {
	return filepath.Join(fixtureRoot(s.backend), filepath.FromSlash(objectKey(id)))
}
func (s *Storage) testAgent() (*agent.Agent, func()) {
	repo, finish := s.API()
	http, stop := objectapi.LocalHTTP(repo)
	client, _ := objectapi.New("http://storage.local")
	client.HTTP = http
	return agent.New(client, fixtureRoot(s.backend), sourceplugin.Embedded), func() { stop(); finish() }
}
func (s *Storage) backup(source string) (string, error) {
	a, close := s.testAgent()
	defer close()
	return a.Backup(source)
}
func (s *Storage) backupFile(source string, _ os.FileInfo) (string, error) {
	id, err := s.backup(source)
	if err != nil {
		return "", err
	}
	var session Session
	if err = s.read(id, 'S', &session); err != nil {
		return "", err
	}
	_ = s.backend.Remove(objectKey(id))
	return session.Files[0], nil
}
func (s *Storage) restoreCommand(args []string, to bool, out io.Writer) error {
	a, close := s.testAgent()
	defer close()
	return a.Restore(args, out)
}
func (s *Storage) sessionReferences() ([]Reference, error) {
	var refs []Reference
	err := s.walkObjects(func(id string, e error) error {
		if e != nil {
			return e
		}
		if !validID(id, 'S') {
			return nil
		}
		session, files, e := s.sessionFiles(id)
		if e != nil {
			return e
		}
		listing := make([]ReferenceFile, 0, len(files))
		for _, f := range files {
			listing = append(listing, ReferenceFile{ID: f.id, Path: f.relative, Size: f.metadata.Size, Failed: f.metadata.Error != ""})
		}
		refs = append(refs, Reference{Session: id, Directory: session.Directory, Started: session.Started, Comment: session.Comment, Status: session.CompletionStatus(), Format: referenceFormat, Files: &listing})
		return nil
	})
	sort.Slice(refs, func(i, j int) bool { return refs[i].Started > refs[j].Started })
	return refs, err
}

func (s *Storage) gc(out io.Writer) error       { return s.gcOptions(out, false, false) }
func (s *Storage) beginBackup() (func(), error) { return s.beginWrite("backup") }

type rejectingDiffWriter struct{}

func (rejectingDiffWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func (s *Storage) list(args []string, out io.Writer) error {
	a, close := s.testAgent()
	defer close()
	return a.List(args, out)
}

func fixtureRoot(backend storageBackend) string {
	if local, ok := backend.(*filesystemStorage); ok {
		return local.root
	}
	return ""
}

type Reference = model.Reference
type ReferenceFile = model.ReferenceFile

const referenceFormat = model.ReferenceFormat
