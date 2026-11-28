package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Each configured endpoint has its own local cache. Storage never sees this path.
func cacheDirectory(configPath, endpoint string) string {
	return filepath.Join(filepath.Dir(configPath), "agent", "sessions", hash([]byte(endpoint)))
}
func (s *Agent) cachedReference(id string) (Reference, bool) {
	if s.cacheDir == "" {
		return Reference{}, false
	}
	data, err := os.ReadFile(filepath.Join(s.cacheDir, id+".yaml"))
	var ref Reference
	if err != nil || yaml.Unmarshal(data, &ref) != nil || ref.Session != id || !validReferenceListing(ref) {
		return Reference{}, false
	}
	return ref, true
}
func (s *Agent) saveReference(ref Reference) (bool, error) {
	if s.cacheDir == "" {
		return false, nil
	}
	data, err := encode(ref)
	if err != nil {
		return false, err
	}
	if err = os.MkdirAll(s.cacheDir, 0700); err != nil {
		return false, err
	}
	target := filepath.Join(s.cacheDir, ref.Session+".yaml")
	old, err := os.ReadFile(target)
	if err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err == nil {
		var oldRef Reference
		if yaml.Unmarshal(old, &oldRef) == nil && oldRef.Format > referenceFormat {
			return false, fmt.Errorf("unsupported cache format %d", oldRef.Format)
		}
	}
	temp, err := os.CreateTemp(s.cacheDir, ".session-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	if err = errors.Join(writeErr, temp.Close()); err != nil {
		return false, err
	}
	if err = os.Rename(temp.Name(), target); err != nil {
		return false, err
	}
	return true, nil
}
func (s *Agent) cacheSession(id string) {
	if s.cacheDir == "" {
		return
	}
	ref, err := s.buildReference(id)
	if err == nil {
		_, err = s.saveReference(ref)
	}
	if err != nil {
		s.logger.Printf("session cache %s: %v; run refresh to rebuild", id, err)
	}
}

// refresh rebuilds local display data from authoritative objects via the API.
func (s *Agent) refresh(out io.Writer) error {
	var entries []os.DirEntry
	var failures []error
	// Only prune entries that existed before storage took its inventory.
	// A concurrent backup may publish new references while refresh is running.
	if s.cacheDir != "" {
		var err error
		entries, err = os.ReadDir(s.cacheDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	ids, err := s.client.Sessions()
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(ids))
	refreshed, unchanged, failed := 0, 0, 0
	s.sessionListings = make(map[string]Reference)
	for _, id := range ids {
		live[id] = true
		ref, err := s.buildReference(id)
		changed := false
		if err == nil {
			changed, err = s.saveReference(ref)
		}
		if err != nil {
			failed++
			failures = append(failures, fmt.Errorf("session %s: %w", id, err))
			continue
		}
		s.sessionListings[id] = ref
		if changed {
			refreshed++
		} else {
			unchanged++
		}
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if entry.Type().IsRegular() && ok && validID(id, 'S') && !live[id] {
			if err := os.Remove(filepath.Join(s.cacheDir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				failures = append(failures, err)
			}
		}
	}
	_, err = fmt.Fprintf(out, "Sessions: %d refreshed, %d unchanged, %d failed\n", refreshed, unchanged, failed)
	return errors.Join(append(failures, err)...)
}
