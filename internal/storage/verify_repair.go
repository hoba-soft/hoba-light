package storage

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

type recoveryCandidate struct {
	source string
	file   *File
}

func checkRecovery(id, name string, out any, rings ...*objectcrypto.Ring) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("recovery source is not a regular file")
	}
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	return checkRecoveryReader(id, &filesystemReader{File: file, size: info.Size()}, out, rings...)
}

func checkRecoveryReader(id string, source storageReader, out any, rings ...*objectcrypto.Ring) error {
	var ring *objectcrypto.Ring
	if len(rings) > 0 {
		ring = rings[0]
	}
	decoded, err := ring.Open(context.Background(), id, source)
	if err != nil {
		return err
	}
	defer decoded.Close()
	return checkPlainRecovery(id, decoded, out)
}

func checkPlainRecovery(id string, source storageReader, out any) error {
	if validID(id, 'B') {
		z, err := zip.NewReader(source, source.Size())
		if err != nil {
			return err
		}
		if len(z.File) != 1 {
			return errors.New("blob must contain exactly one file")
		}
		r, err := z.File[0].Open()
		if err != nil {
			return err
		}
		h := sha256.New()
		size, err := io.Copy(h, r)
		if err = errors.Join(err, r.Close()); err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != id[:64] {
			return errors.New("blob checksum mismatch")
		}
		if out, ok := out.(*int64); ok {
			*out = size
		}
		return nil
	}
	data, err := io.ReadAll(source)
	if err != nil {
		return err
	}
	if out == nil {
		if validID(id, 'S') {
			out = &Session{}
		} else {
			out = &File{}
		}
	}
	return decodeObject(id, id[64], data, out)
}

func (s *Storage) checkStoredRecovery(id, key string, out any) error {
	info, err := s.backend.Inspect(key)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("recovery source is not a regular file")
	}
	source, err := s.backend.Open(key)
	if err != nil {
		return err
	}
	return checkRecoveryReader(id, source, out, s.crypto)
}

// inspect and validate active storage using the same blob size and checksum
// rules used to select and then activate trash copies.
func (s *Storage) checkActiveRecoveryBlob(id string) (int64, error) {
	if !validID(id, 'B') {
		return 0, errors.New("invalid blob reference")
	}
	if err := s.regularObject(id); err != nil {
		return 0, err
	}
	content, err := s.openBlob(context.Background(), id)
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(io.Discard, content)
	return size, errors.Join(err, content.Close())
}

type recoveryBlob struct {
	size      int64
	source    string // empty for a valid active blob
	available bool
}

func (v *verifier) usableRecoveryBlob(id string) recoveryBlob {
	if cached, ok := v.recoveryBlobs[id]; ok {
		return cached
	}
	result := v.lookupRecoveryBlob(id)
	v.recoveryBlobs[id] = result
	return result
}

func (v *verifier) lookupRecoveryBlob(id string) recoveryBlob {
	if active := v.inspectBlob(id); active.err == nil {
		return recoveryBlob{size: active.size, available: true}
	} else if objectcrypto.Unverified(active.err) {
		return recoveryBlob{}
	}
	// Repair creates missing objects and can replace a broken regular file.
	// It cannot safely replace a directory, symlink or unsafe bucket.
	if err := v.store.regularObject(id); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return recoveryBlob{}
	}
	var result recoveryBlob
	if err := v.scanTrash(id, func(key string) bool {
		if v.store.checkStoredRecovery(id, key, &result.size) != nil {
			return false
		}
		result.source, result.available = key, true
		return true
	}); err != nil {
		return recoveryBlob{}
	}
	return result
}

// planFileRecovery checks dependencies without registering or activating any
// repair. Copies referenced only by rejected file metadata remain untouched.
func (v *verifier) planFileRecovery(f File) (map[string]string, bool) {
	if len(fileIdentityErrors(f)) != 0 {
		return nil, false
	}
	var missing map[string]string
	for _, chunk := range f.ContentChunks() {
		blob := v.usableRecoveryBlob(chunk.Blob)
		if !blob.available || blob.size != chunk.Size {
			return nil, false
		}
		if blob.source != "" {
			if missing == nil {
				missing = make(map[string]string)
			}
			missing[chunk.Blob] = blob.source
		}
	}
	return missing, true
}

func (v *verifier) scanTrash(id string, visit func(string) bool) error {
	info, err := v.store.backend.Inspect("trash")
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("trash is not a real directory")
	}
	return v.store.backend.Scan("trash", func(entry fs.DirEntry) error {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), id+"-") {
			return nil
		}
		if visit(path.Join("trash", entry.Name())) {
			return errStopStorageScan
		}
		return nil
	})
}

func (v *verifier) registerRecovery(id string, candidate recoveryCandidate) {
	if _, exists := v.recovery[id]; !exists {
		v.recovery[id] = candidate
		v.print("Recoverable %s from trash: %s\n", id, browserText(candidate.source))
	}
}

func (v *verifier) findFileRecovery(id string, out *File) bool {
	var selected string
	var chosen File
	var prerequisites map[string]string
	ambiguous := false
	err := v.scanTrash(id, func(key string) bool {
		var f File
		if err := v.store.checkStoredRecovery(id, key, &f); err != nil {
			return false
		}
		needed, usable := v.planFileRecovery(f)
		if !usable {
			return false
		}
		if selected == "" {
			selected, chosen, prerequisites = key, f, needed
		} else if !slices.Equal(chosen.ContentChunks(), f.ContentChunks()) {
			ambiguous = true
			return true
		}
		return false
	})
	if ambiguous {
		v.print("Ambiguous recovery %s: usable trash copies have different chunk references\n", id)
		return false
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			v.print("Cannot search trash for file %s: %s\n", id, browserText(err.Error()))
		}
		return false
	}
	if selected == "" {
		return false
	}
	for id, key := range prerequisites {
		v.registerRecovery(id, recoveryCandidate{source: key})
	}
	v.registerRecovery(id, recoveryCandidate{source: selected, file: &chosen})
	*out = chosen
	return true
}

func (v *verifier) findTrash(id string, kind byte, out any) bool {
	if !validID(id, kind) {
		return false
	}
	if candidate, ok := v.recovery[id]; ok {
		if err := v.store.checkStoredRecovery(id, candidate.source, out); err != nil {
			return false
		}
		if candidate.file == nil {
			return true
		}
		file, ok := out.(*File)
		return ok && slices.Equal(candidate.file.ContentChunks(), file.ContentChunks())
	}
	if v.searched[id] {
		return false
	}
	v.searched[id] = true
	switch kind {
	case 'B':
		blob := v.usableRecoveryBlob(id)
		if blob.source == "" {
			return false
		}
		v.registerRecovery(id, recoveryCandidate{source: blob.source})
		return true
	case 'F':
		file, ok := out.(*File)
		return ok && v.findFileRecovery(id, file)
	default:
		found := false
		_ = v.scanTrash(id, func(key string) bool {
			if v.store.checkStoredRecovery(id, key, out) != nil {
				return false
			}
			v.registerRecovery(id, recoveryCandidate{source: key})
			found = true
			return true
		})
		return found
	}
}

// Failure to read a file is not evidence that its metadata is malformed.
func (s *Storage) readActiveRecoveryFile(id string, out any) (error, bool) {
	if err := s.regularObject(id); err != nil {
		return err, errors.Is(err, fs.ErrNotExist)
	}
	data, err := s.backend.Read(objectKey(id))
	if err != nil {
		return err, errors.Is(err, fs.ErrNotExist)
	}
	data, err = s.crypto.Decode(id, data)
	if err != nil {
		return err, false
	}
	err = decodeObject(id, 'F', data, out)
	return err, err != nil
}

func (v *verifier) metadata(id string, kind byte, out any) error {
	var err error
	if kind == 'F' {
		var canReplace bool
		err, canReplace = v.store.readActiveRecoveryFile(id, out)
		if !canReplace {
			return err
		}
	} else {
		err = v.store.regularObject(id)
		if err == nil {
			err = v.store.read(id, kind, out)
		}
		if err == nil {
			return nil
		}
	}
	if objectcrypto.Unverified(err) {
		return err
	}
	if v.findTrash(id, kind, out) {
		// Continue traversing a valid recovery candidate without altering storage.
		v.issue("object "+id, err)
		return nil
	}
	return err
}
func (s *Storage) repairObject(id string, c recoveryCandidate) error {
	if err := s.backend.EnsureNamespace(path.Dir(objectKey(id)), true); err != nil {
		return err
	}
	tmp, err := newStorageStage(s.backend, ".repair-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	info, e := s.backend.Inspect(c.source)
	if e != nil || !info.Mode().IsRegular() {
		tmp.Close()
		return errors.New("recovery source is not a regular file")
	}
	input, err := s.backend.Open(c.source)
	if err != nil {
		tmp.Close()
		return err
	}
	_, err = io.Copy(tmp, input)
	err = errors.Join(err, input.Close(), tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	// Revalidate staged bytes in case the source changed after verification.
	var file File
	var metadata any
	if validID(id, 'F') {
		metadata = &file
	}
	if err = checkRecovery(id, name, metadata, s.crypto); err != nil {
		return err
	}
	if metadata != nil {
		if c.file == nil || !slices.Equal(c.file.ContentChunks(), file.ContentChunks()) {
			return errors.New("recovery file chunk references changed after planning")
		}
		if err := errors.Join(fileIdentityErrors(file)...); err != nil {
			return err
		}
		for _, chunk := range file.ContentChunks() {
			size, err := s.checkActiveRecoveryBlob(chunk.Blob)
			if err != nil {
				return fmt.Errorf("cannot activate file metadata with unavailable blob %s: %w", chunk.Blob, err)
			}
			if size != chunk.Size {
				return fmt.Errorf("cannot activate file metadata: blob %s has size %d, want %d", chunk.Blob, size, chunk.Size)
			}
		}
	}
	if info, e := s.backend.Inspect(objectKey(id)); e == nil {
		if !info.Mode().IsRegular() {
			return errors.New("refusing to replace a non-regular object")
		}
		if metadata != nil {
			var active File
			if readErr, canReplace := s.readActiveRecoveryFile(id, &active); !canReplace {
				if readErr != nil {
					return fmt.Errorf("cannot verify active file metadata: %w", readErr)
				}
				return errors.New("refusing to replace valid active file metadata")
			}
		}
		if err = s.trashObject(id, "broken"); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return publishStorageStage(s.backend, objectKey(id), name, true)
}

func (v *verifier) resolveSession(prefix string) (string, error) {
	id, err := v.store.resolve(prefix, 'S')
	if err == nil {
		return id, nil
	}
	// Only an explicitly requested session may be resurrected solely from trash.
	if err.Error() != "object not found" {
		return "", err
	}
	raw := strings.TrimSuffix(prefix, "S")
	if len(raw) < 8 || len(raw) > 64 {
		return "", err
	}
	if _, e := hex.DecodeString(raw + strings.Repeat("0", len(raw)%2)); e != nil {
		return "", err
	}
	raw = strings.ToLower(raw)
	entries, e := storageEntries(v.store.backend, "trash")
	if e != nil {
		return "", err
	}
	found := ""
	for _, entry := range entries {
		name := entry.Name()
		if len(name) < 67 || name[65] != '-' || !validID(name[:65], 'S') || !strings.HasPrefix(name, raw) {
			continue
		}
		candidate := name[:65]
		if v.store.checkStoredRecovery(candidate, path.Join("trash", name), nil) != nil {
			continue
		}
		if found != "" && found != candidate {
			return "", fmt.Errorf("ambiguous hash: provide more characters")
		}
		found = candidate
	}
	if found == "" {
		return "", err
	}
	return found, nil
}
