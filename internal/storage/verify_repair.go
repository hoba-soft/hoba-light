package storage

import (
	"archive/zip"
	"compress/flate"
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

// ZIP can interpret an early EOF as malformed bytes. Keep the underlying
// I/O error even if the decoder masks it while searching for the directory.
type recoveryReader struct {
	storageReader
	readErr error
}

func (r *recoveryReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.storageReader.ReadAt(p, off)
	if n < len(p) && off+int64(n) < r.Size() && (err == nil || err == io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		r.readErr = err
	}
	return n, err
}

func checkRecoveryReader(id string, source storageReader, out any, rings ...*objectcrypto.Ring) error {
	var ring *objectcrypto.Ring
	if len(rings) > 0 {
		ring = rings[0]
	}
	decoded, err := ring.Open(context.Background(), id, &recoveryReader{storageReader: source})
	if err != nil {
		return err
	}
	reader, ok := decoded.(*recoveryReader)
	if !ok {
		reader = &recoveryReader{storageReader: decoded}
	}
	err = checkPlainRecovery(id, reader, out)
	// A ZIP decoder may report unexpected EOF for inconsistent sizes.
	// An actual short backend read always overrides that diagnosis.
	if reader.readErr != nil {
		err = reader.readErr
	}
	if closeErr := decoded.Close(); closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return err
}

// Only errors demonstrated by decoded bytes authorize replacement. Backend,
// decryption and close errors leave the candidate's validity unknown.
type corruptRecovery struct{ error }

func provenCorrupt(err error) bool {
	_, ok := err.(corruptRecovery)
	return ok
}

func archiveFailure(err error) error {
	var corrupt flate.CorruptInputError
	if err == io.ErrUnexpectedEOF || errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) || errors.As(err, &corrupt) {
		return corruptRecovery{err}
	}
	return err
}

func checkPlainRecovery(id string, source storageReader, out any) error {
	if validID(id, 'B') {
		z, err := zip.NewReader(source, source.Size())
		if err != nil {
			return archiveFailure(err)
		}
		if len(z.File) != 1 {
			return corruptRecovery{errors.New("blob must contain exactly one file")}
		}
		r, err := z.File[0].Open()
		if err != nil {
			return archiveFailure(err)
		}
		h := sha256.New()
		size, err := io.Copy(h, r)
		if closeErr := r.Close(); closeErr != nil && !errors.Is(err, closeErr) {
			return errors.Join(err, closeErr)
		}
		if err != nil {
			return archiveFailure(err)
		}
		if hex.EncodeToString(h.Sum(nil)) != id[:64] {
			return corruptRecovery{errors.New("blob checksum mismatch")}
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
	if int64(len(data)) != source.Size() {
		return io.ErrUnexpectedEOF
	}
	if out == nil {
		if validID(id, 'S') {
			out = &Session{}
		} else {
			out = &File{}
		}
	}
	if err := decodeObject(id, id[64], data, out); err != nil {
		return corruptRecovery{err}
	}
	return nil
}

func (s *Storage) checkStoredRecovery(id, key string, out any) error {
	info, err := s.backend.Inspect(key)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("recovery source is not a regular file")
	}
	return s.checkOpenRecovery(id, key, out)
}

func (s *Storage) checkOpenRecovery(id, key string, out any) error {
	source, err := s.backend.Open(key)
	if err != nil {
		return err
	}
	return checkRecoveryReader(id, source, out, s.crypto)
}

// Only a missing bucket or object at inspection establishes absence.
// Open, decryption and close can report unrelated missing temporary files.
type missingActiveBlob struct{ error }

func (e missingActiveBlob) Unwrap() error { return e.error }

// Inspect and validate active storage using the same blob size and checksum
// rules used to select and then activate trash copies.
func (s *Storage) checkActiveRecoveryBlob(id string) (int64, error) {
	if !validID(id, 'B') {
		return 0, errors.New("invalid blob reference")
	}
	if err := s.regularObject(id); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, missingActiveBlob{err}
		}
		return 0, err
	}
	var size int64
	err := s.checkOpenRecovery(id, objectKey(id), &size)
	return size, err
}

type recoveryBlob struct {
	size      int64
	source    string // empty for a valid active blob
	available bool
	err       error // inconclusive inspection, distinct from a missing or invalid blob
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
	} else if _, missing := active.err.(missingActiveBlob); !missing && !provenCorrupt(active.err) {
		return recoveryBlob{err: active.err}
	}
	var result recoveryBlob
	if err := v.scanTrash(id, func(key string) bool {
		if err := v.store.checkStoredRecovery(id, key, &result.size); err != nil {
			if !provenCorrupt(err) {
				result.err = fmt.Errorf("%s: %w", key, err)
			}
			return false
		}
		result.source, result.available, result.err = key, true, nil
		return true
	}); err != nil {
		return recoveryBlob{err: err}
	}
	return result
}

// planFileRecovery checks dependencies without registering or activating any
// repair. Copies referenced only by rejected file metadata remain untouched.
func (v *verifier) planFileRecovery(f File) (map[string]string, bool, error) {
	if len(fileIdentityErrors(f)) != 0 {
		return nil, false, nil
	}
	var missing map[string]string
	for _, chunk := range f.ContentChunks() {
		blob := v.usableRecoveryBlob(chunk.Blob)
		if blob.err != nil {
			return nil, false, fmt.Errorf("blob %s: %w", chunk.Blob, blob.err)
		}
		if !blob.available || blob.size != chunk.Size {
			return nil, false, nil
		}
		if blob.source != "" {
			if missing == nil {
				missing = make(map[string]string)
			}
			missing[chunk.Blob] = blob.source
		}
	}
	return missing, true, nil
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
	var uncertain error
	err := v.scanTrash(id, func(key string) bool {
		var f File
		if err := v.store.checkStoredRecovery(id, key, &f); err != nil {
			if provenCorrupt(err) {
				return false
			}
			uncertain = fmt.Errorf("%s: %w", key, err)
			return true
		}
		needed, usable, err := v.planFileRecovery(f)
		if err != nil {
			uncertain = fmt.Errorf("%s: %w", key, err)
			return true
		}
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
	if uncertain != nil {
		v.print("Cannot verify recovery candidates for file %s: %s\n", id, browserText(uncertain.Error()))
		return false
	}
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
func (s *Storage) readActiveRecoveryMetadata(id string, kind byte, out any) (error, bool) {
	if err := s.regularObject(id); err != nil {
		return err, errors.Is(err, fs.ErrNotExist)
	}
	data, err := s.backend.Read(objectKey(id))
	if err != nil {
		return err, false
	}
	data, err = s.crypto.Decode(id, data)
	if err != nil {
		return err, false
	}
	err = decodeObject(id, kind, data, out)
	return err, err != nil
}

func (v *verifier) metadata(id string, kind byte, out any) error {
	err, canReplace := v.store.readActiveRecoveryMetadata(id, kind, out)
	if !canReplace {
		return err
	}
	if v.findTrash(id, kind, out) {
		// Continue traversing a valid recovery candidate without altering storage.
		v.issue("object "+id, err)
		return nil
	}
	return err
}

// Recheck the active object using the same read path as planning. An object
// that became valid or unreadable must never be moved aside as broken.
func (s *Storage) confirmBroken(id string) error {
	var err error
	var broken bool
	if validID(id, 'B') {
		_, err = s.checkActiveRecoveryBlob(id)
		broken = provenCorrupt(err)
	} else {
		var out any = &File{}
		if validID(id, 'S') {
			out = &Session{}
		}
		err, broken = s.readActiveRecoveryMetadata(id, id[64], out)
	}
	if err == nil {
		return errors.New("refusing to replace a valid active object")
	}
	if !broken || errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot verify active object: %w", err)
	}
	return nil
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
		if err := s.confirmBroken(id); err != nil {
			return err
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
