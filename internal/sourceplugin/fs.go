package sourceplugin

import (
	"context"
	"errors"
	"io"
	"net/rpc"
	"os"
	"path/filepath"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
)

type scanEntry struct {
	entry Entry
	err   error
}

type snapshot struct {
	path string
	info os.FileInfo
}

type fileStream struct {
	file *os.File
	info os.FileInfo
	mu   sync.Mutex
}

type filesystem struct {
	ctx      context.Context
	scan     chan scanEntry
	scanDone chan struct{}
	mu       sync.Mutex
	files    []snapshot
	streams  map[uint64]*fileStream
}

// ServeFS serves one scan session. Closing the transport closes all open files.
func ServeFS(conn io.ReadWriteCloser) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer conn.Close()
	fs := &filesystem{ctx: ctx, streams: make(map[uint64]*fileStream)}
	server := rpc.NewServer()
	if err := server.RegisterName(service, fs); err != nil {
		panic(err)
	}
	server.ServeConn(&cancelOnReadError{ReadWriteCloser: conn, cancel: cancel})
	cancel()
	if fs.scanDone != nil {
		<-fs.scanDone
	}
	for _, stream := range fs.streams {
		_ = stream.file.Close()
	}
}

type cancelOnReadError struct {
	io.ReadWriteCloser
	cancel context.CancelFunc
}

func (c *cancelOnReadError) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	if err != nil {
		c.cancel()
	}
	return n, err
}

func (fs *filesystem) Scan(req ScanRequest, root *ScanRoot) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.scan != nil {
		return errors.New("scan already started")
	}
	abs, err := filepath.Abs(req.Source)
	if err != nil {
		return err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup source must not be a symlink")
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errors.New("backup source must be a directory or regular file")
	}
	root.Directory = abs
	root.SingleFile = !info.IsDir()
	if root.SingleFile {
		root.Directory = filepath.Dir(abs)
	}
	req.Source = abs
	excluded, err := sourceExclusion(req)
	if err != nil {
		return err
	}
	rules, err := config.CompileExcludes(req.Exclude)
	if err != nil {
		return err
	}
	fs.scan = make(chan scanEntry, 64)
	fs.scanDone = make(chan struct{})
	go fs.walk(abs, *root, excluded, rules)
	return nil
}

func (fs *filesystem) walk(source string, root ScanRoot, excluded func(string, os.DirEntry) bool, rules []config.ExcludeRule) {
	defer close(fs.scanDone)
	defer close(fs.scan)
	send := func(e scanEntry) error {
		select {
		case fs.scan <- e:
			return nil
		case <-fs.ctx.Done():
			return fs.ctx.Err()
		}
	}
	err := filepath.WalkDir(source, func(name string, d os.DirEntry, walkErr error) error {
		if err := fs.ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root.Directory, name)
		if err != nil {
			return err
		}
		entry := Entry{Path: filepath.ToSlash(rel), Directory: d != nil && d.IsDir()}
		if walkErr != nil {
			entry.Error = walkErr.Error()
			return send(scanEntry{entry: entry})
		}
		if (rel != "." && config.Excluded(rules, entry.Path, entry.Directory)) || excluded(name, d) {
			if entry.Directory {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Directory {
			info, err := os.Stat(name)
			if err != nil {
				entry.Error = err.Error()
			} else {
				if !info.Mode().IsRegular() {
					return nil
				}
				entry.Metadata = model.Identity{Size: info.Size(), Created: CreationTime(name, info), Modified: timestamp(info.ModTime())}
				fs.mu.Lock()
				fs.files = append(fs.files, snapshot{name, info})
				entry.ID = uint64(len(fs.files))
				fs.mu.Unlock()
			}
		}
		return send(scanEntry{entry: entry})
	})
	if err != nil && fs.ctx.Err() == nil {
		_ = send(scanEntry{err: err})
	}
}

func (fs *filesystem) Next(_ struct{}, reply *ScanReply) error {
	fs.mu.Lock()
	scan := fs.scan
	fs.mu.Unlock()
	if scan == nil {
		return errors.New("scan has not started")
	}
	// Wait for one entry, then include the entries already available.
	for len(reply.Entries) < 64 {
		entry, ok := <-scan
		if !ok {
			reply.Done = true
			break
		}
		if entry.err != nil {
			reply.Error = entry.err.Error()
			reply.Done = true
			break
		}
		reply.Entries = append(reply.Entries, entry.entry)
		if len(scan) == 0 {
			break
		}
	}
	return nil
}

func SameFile(before, after os.FileInfo) bool {
	return before != nil && after.Mode().IsRegular() &&
		os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func (fs *filesystem) Open(id uint64, _ *struct{}) error {
	fs.mu.Lock()
	if id == 0 || id > uint64(len(fs.files)) {
		fs.mu.Unlock()
		return errors.New("unknown file")
	}
	snapshot := fs.files[id-1]
	fs.mu.Unlock()
	file, info, err := OpenRegularFile(snapshot.path)
	if err != nil {
		return err
	}
	if !SameFile(snapshot.info, info) {
		_ = file.Close()
		return errors.New("source file changed after scanning; retry backup")
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.streams[id] != nil {
		_ = file.Close()
		return errors.New("file is already open")
	}
	fs.streams[id] = &fileStream{file: file, info: info}
	return nil
}

func (fs *filesystem) stream(id uint64) (*fileStream, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if stream := fs.streams[id]; stream != nil {
		return stream, nil
	}
	return nil, errors.New("file is not open")
}

func (fs *filesystem) Read(id uint64, reply *ReadReply) error {
	stream, err := fs.stream(id)
	if err != nil {
		return err
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	data := make([]byte, chunkSize)
	n, err := stream.file.Read(data)
	reply.Data, reply.EOF = data[:n], err == io.EOF
	if reply.EOF {
		err = nil
	}
	return err
}

func (fs *filesystem) Check(id uint64, _ *struct{}) error {
	stream, err := fs.stream(id)
	if err != nil {
		return err
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	after, err := stream.file.Stat()
	if err == nil && !SameFile(stream.info, after) {
		err = errors.New("source file changed while reading; retry backup")
	}
	return err
}

func (fs *filesystem) Close(id uint64, _ *struct{}) error {
	fs.mu.Lock()
	stream := fs.streams[id]
	delete(fs.streams, id)
	fs.mu.Unlock()
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.file.Close()
}
