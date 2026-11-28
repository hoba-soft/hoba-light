package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"testing/fstest"
)

type memoryStorage struct {
	mu                sync.Mutex
	files             fstest.MapFS
	sequence, writers int
	maintenance       bool
}

func newMemoryStorage() *memoryStorage {
	return &memoryStorage{files: fstest.MapFS{
		"objects":  {Mode: fs.ModeDir | 0700},
		"sessions": {Mode: fs.ModeDir | 0700},
	}}
}
func (m *memoryStorage) snapshot() fstest.MapFS {
	m.mu.Lock()
	defer m.mu.Unlock()
	files := fstest.MapFS{}
	for key, file := range m.files {
		copy := *file
		files[key] = &copy
	}
	return files
}
func (m *memoryStorage) Read(key string) ([]byte, error)         { return fs.ReadFile(m.snapshot(), key) }
func (m *memoryStorage) Stat(key string) (fs.FileInfo, error)    { return fs.Stat(m.snapshot(), key) }
func (m *memoryStorage) Inspect(key string) (fs.FileInfo, error) { return m.Stat(key) }
func (m *memoryStorage) Scan(key string, visit func(fs.DirEntry) error) error {
	entries, err := fs.ReadDir(m.snapshot(), key)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := visit(entry); err != nil {
			if errors.Is(err, errStopStorageScan) {
				return nil
			}
			return err
		}
	}
	return nil
}

func (m *memoryStorage) Walk(key string, visit fs.WalkDirFunc) error {
	return fs.WalkDir(m.snapshot(), key, visit)
}
func (m *memoryStorage) EnsureNamespace(key string, safe bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key != "." {
		m.files[key] = &fstest.MapFile{Mode: fs.ModeDir | 0700}
	}
	return nil
}
func (m *memoryStorage) Write(key string, r io.Reader, safe bool) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[key] = &fstest.MapFile{Data: data, Mode: 0600}
	return nil
}
func (m *memoryStorage) Move(from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	file, ok := m.files[from]
	if !ok {
		return fs.ErrNotExist
	}
	m.files[to] = file
	delete(m.files, from)
	return nil
}
func (m *memoryStorage) Remove(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files[key]; !ok {
		return fs.ErrNotExist
	}
	delete(m.files, key)
	return nil
}
func (m *memoryStorage) Reserve(namespace, pattern string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sequence++
	key := path.Join(namespace, strings.Replace(pattern, "*", fmt.Sprint(m.sequence), 1))
	m.files[key] = &fstest.MapFile{Mode: 0600}
	return key, nil
}
func (m *memoryStorage) LocalRoot() string { return "" }

type discardLog struct{ io.Writer }

func (discardLog) Close() error                          { return nil }
func (m *memoryStorage) NewLog() (io.WriteCloser, error) { return discardLog{io.Discard}, nil }

type memoryStorageReader struct{ *bytes.Reader }

func (*memoryStorageReader) Close() error { return nil }
func (m *memoryStorage) Open(key string) (storageReader, error) {
	data, err := m.Read(key)
	if err != nil {
		return nil, err
	}
	return &memoryStorageReader{bytes.NewReader(data)}, nil
}
func (m *memoryStorage) BeginWrite(string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.maintenance {
		return nil, errors.New("maintenance active")
	}
	m.writers++
	return func() { m.mu.Lock(); defer m.mu.Unlock(); m.writers-- }, nil
}
func (m *memoryStorage) BeginMaintenance(string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.maintenance || m.writers != 0 {
		return nil, errors.New("storage busy")
	}
	m.maintenance = true
	return func() { m.mu.Lock(); defer m.mu.Unlock(); m.maintenance = false }, nil
}

type failingStorage struct {
	storageBackend
	failure error
}

func (s failingStorage) BeginWrite(string) (func(), error)       { return nil, s.failure }
func (s failingStorage) BeginMaintenance(string) (func(), error) { return nil, s.failure }

type interruptedStorageReader struct{ sent bool }

func (r *interruptedStorageReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.ErrUnexpectedEOF
	}
	r.sent = true
	return copy(p, "partial"), nil
}

type trackedStorage struct {
	storageBackend
	opened, closed int
}
type trackedStorageReader struct {
	storageReader
	owner *trackedStorage
}

func (r *trackedStorageReader) Close() error { r.owner.closed++; return r.storageReader.Close() }
func (s *trackedStorage) Open(key string) (storageReader, error) {
	reader, err := s.storageBackend.Open(key)
	if err != nil {
		return nil, err
	}
	s.opened++
	return &trackedStorageReader{storageReader: reader, owner: s}, nil
}

func (m *memoryStorage) Activity() (storageActivity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return storageActivity{writers: m.writers, maintenance: m.maintenance}, nil
}

func (m *memoryStorage) Create(key string, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files[key]; ok {
		return fs.ErrExist
	}
	m.files[key] = &fstest.MapFile{Data: data, Mode: 0600}
	return nil
}
