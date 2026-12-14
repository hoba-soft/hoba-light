package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (s *Agent) readObject(id string) ([]byte, error) {
	data, err := s.client.Read(id)
	if err != nil {
		return nil, err
	}
	return s.crypto.Decode(id, data)
}
func (s *Agent) openObject(id string) (storageReader, error) {
	source, err := s.client.Open(id)
	if err != nil {
		return nil, err
	}
	return s.crypto.Open(s.client.Context, id, source)
}
func (s *Agent) newBackupStage() (*os.File, error) {
	return os.CreateTemp("", "hobalight-blob-*")
}
func (s *Agent) createBackupStage(id, name string) (int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	create := func(file *os.File) (int64, error) {
		info, e := file.Stat()
		if e != nil {
			return 0, e
		}
		if e = s.client.Create(id, file); e != nil {
			return 0, e
		}
		return info.Size(), nil
	}
	if !s.crypto.Enabled() {
		return create(f)
	}
	encrypted, err := s.crypto.Encrypt(id, contextInput{ctx: s.client.Context, reader: f})
	if err != nil {
		return 0, err
	}
	stage, err := os.CreateTemp("", "hobalight-encrypted-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err = io.Copy(stage, encrypted); err != nil {
		return 0, err
	}
	if _, err = stage.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	return create(stage)
}

func (s *Agent) putAgent(id string, data []byte) error {
	old, err := s.readObject(id)
	if err == nil {
		if bytes.Equal(old, data) {
			return nil
		}
		return fmt.Errorf("object %s: content conflict; existing object preserved", id)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	encrypted, encodeErr := s.crypto.Encode(id, data)
	if encodeErr != nil {
		return encodeErr
	}
	err = s.client.Create(id, bytes.NewReader(encrypted))
	if errors.Is(err, fs.ErrExist) {
		old, e := s.readObject(id)
		if e != nil {
			return e
		}
		if bytes.Equal(old, data) {
			return nil
		}
		return fmt.Errorf("object %s: content conflict; existing object preserved", id)
	}
	return err
}
func (s *Agent) agentReferences(stats map[string]tableStats) ([]Reference, error) {
	ids, err := s.client.Sessions()
	if err != nil {
		return nil, err
	}
	refs := make([]Reference, 0, len(ids))
	previous := s.sessionListings
	s.sessionListings = make(map[string]Reference)
	for _, id := range ids {
		if stats != nil {
			if ref, st, ok := s.cachedSummary(id); ok {
				stats[id] = st
				refs = append(refs, ref)
				continue
			}
		}
		ref, exists := previous[id]
		var e error
		if !exists {
			ref, exists = s.cachedReference(id)
		}
		if !exists {
			ref, e = s.buildReference(id)
		}
		if e != nil {
			return nil, e
		}
		refs = append(refs, ref)
		if stats != nil {
			stats[id] = s.referenceStats([]Reference{ref})[id]
		} else {
			s.sessionListings[id] = ref
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, refs[i].Started)
		b, _ := time.Parse(time.RFC3339Nano, refs[j].Started)
		if a.Equal(b) {
			return refs[i].Session < refs[j].Session
		}
		return a.After(b)
	})
	return refs, nil
}
func (s *Agent) resolveAgent(prefix, kinds string) (string, error) {
	if len(prefix) == 64 {
		found := ""
		for _, kind := range kinds {
			id := prefix + string(kind)
			r, err := s.client.Get(id)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			_, readErr := io.Copy(io.Discard, r)
			if err := errors.Join(readErr, r.Close()); err != nil {
				return "", err
			}
			if found != "" {
				return "", errors.New("ambiguous hash: provide more characters")
			}
			found = id
		}
		if found != "" {
			return found, nil
		}
		return "", errors.New("object not found")
	}
	ids, err := s.client.Sessions()
	if err != nil {
		return "", err
	}
	found := map[string]bool{}
	add := func(id string) {
		if len(id) == 65 && strings.ContainsRune(kinds, rune(id[64])) && strings.HasPrefix(id, prefix) {
			found[id] = true
		}
	}
	for _, id := range ids {
		add(id)
	}
	if len(found) > 1 {
		return "", errors.New("ambiguous hash: provide more characters")
	}
	for _, id := range ids {
		if kinds == "S" {
			continue
		}
		var session Session
		if err = s.read(id, 'S', &session); err != nil {
			return "", err
		}
		for _, fid := range session.Files {
			add(fid)
			if strings.Contains(kinds, "B") {
				var f File
				if err = s.read(fid, 'F', &f); err != nil {
					return "", err
				}
				for _, chunk := range f.ContentChunks() {
					add(chunk.Blob)
				}
			}
		}
	}
	if len(found) > 1 {
		return "", errors.New("ambiguous hash: provide more characters")
	}
	for id := range found {
		return id, nil
	}

	return "", errors.New("object not found")
}
func (s *Agent) walkSessionObjects(visit func(string, error) error) error {
	ids, err := s.client.Sessions()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = visit(id, nil); err != nil {
			return err
		}
	}
	return nil
}
func (s *Agent) backupLog(start time.Time) (io.WriteCloser, error) {
	if s.logRoot == "" {
		return discardCloser{}, nil
	}
	if err := os.MkdirAll(s.logRoot, 0700); err != nil {
		return nil, err
	}
	base := start.Format("2006-01-02_15-04-05") + "_" + s.clientName + "_backup"
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s_%d", base, i)
		}
		file, err := os.OpenFile(filepath.Join(s.logRoot, name+".log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if !errors.Is(err, os.ErrExist) {
			return file, err
		}
	}
}

type discardCloser struct{}

func (discardCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardCloser) Close() error                { return nil }
