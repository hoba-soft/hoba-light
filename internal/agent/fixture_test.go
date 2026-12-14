package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
	"github.com/hoba-soft/hoba-light/internal/storage"
)

func newStore(t *testing.T, root string) *Agent {
	t.Helper()
	owner, err := storage.Open(root)
	must(t, err)
	repo, closeRepo := owner.API()
	http, stop := objectapi.LocalHTTP(repo)
	client, err := objectapi.New("http://storage.local")
	must(t, err)
	client.HTTP = http

	a := New(client, root, sourceplugin.Embedded)
	a.cacheDir = cacheDirectory(filepath.Join(t.TempDir(), "config"))
	service := &fixtureService{owner: owner, stop: stop, closeRepo: closeRepo}
	fixtureServices.Store(a, service)
	t.Cleanup(func() { service.stop(); _ = service.closeRepo(); fixtureServices.Delete(a) })
	return a
}
func (s *Agent) object(id string) string {
	return filepath.Join(s.localRoot, filepath.FromSlash("objects/"+id[:2]+"/"+id))
}
func verifyFixture(t *testing.T) (*Agent, string, string, string) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	source := filepath.Join(root, "source")
	writeFile(t, filepath.Join(source, "file"), []byte("content"))
	id, err := s.backup(source)
	must(t, err)
	_, files, err := s.sessionFiles(id)
	must(t, err)
	return s, id, files[0].id, files[0].metadata.ContentChunks()[0].Blob
}

// Cross-component scenarios explicitly close the test service before maintenance.
// These helpers exist only in tests; agent production code never imports storage.
func (s *Agent) verify(args []string, out io.Writer) error {
	return s.fixtureMaintenance(func(owner *storage.Storage) error { return owner.Verify(args, out) })
}
func (s *Agent) gc(out io.Writer) error {
	return s.fixtureMaintenance(func(owner *storage.Storage) error { return owner.GC(out) })
}

type fixtureService struct {
	owner     *storage.Storage
	stop      func()
	closeRepo func() error
}

var fixtureServices sync.Map

func (s *Agent) fixtureMaintenance(op func(*storage.Storage) error) error {
	value, _ := fixtureServices.Load(s)
	service := value.(*fixtureService)
	service.stop()
	_ = service.closeRepo()
	err := op(service.owner)
	repo, closeRepo := service.owner.API()
	http, stop := objectapi.LocalHTTP(repo)
	client, _ := objectapi.New("http://storage.local")
	client.HTTP = http
	s.client = client
	service.stop = stop
	service.closeRepo = closeRepo
	return err
}

func (s *Agent) backupFile(name string, info os.FileInfo) (string, error) {
	return s.backupFileTracked(name, info, &backupFileWrites{})
}

func identity(name string, info os.FileInfo) Identity {
	if info == nil {
		return Identity{Path: portable(name)}
	}
	return Identity{Path: portable(name), Size: info.Size(), Created: creationTime(name, info), Modified: timestamp(info.ModTime())}
}

func (s *Agent) failedFile(name string, info os.FileInfo, cause error) (string, error) {
	return s.failedIdentity(identity(name, info), cause)
}

func (s *Agent) backupFileTracked(name string, info os.FileInfo, writes *backupFileWrites) (string, error) {
	return (&sourceBlobs{Agent: s}).backupStream(identity(name, info), writes, func() (backupInput, error) {
		file, opened, err := openRegularFile(name)
		if err != nil {
			return backupInput{}, sourceFailure(err)
		}
		if !sourceplugin.SameFile(info, opened) {
			_ = file.Close()
			return backupInput{}, sourceFailure(errors.New("source file changed after scanning; retry backup"))
		}
		return backupInput{Reader: sourceReader{file}, close: file.Close, check: func() error {
			after, err := file.Stat()
			if err != nil {
				return sourceFailure(err)
			}
			if !sourceplugin.SameFile(opened, after) {
				return sourceFailure(errors.New("source file changed while reading; retry backup"))
			}
			return nil
		}}, nil
	})
}

type sourceReader struct {
	io.Reader
}

func (r sourceReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		err = sourceFailure(err)
	}
	return n, err
}
