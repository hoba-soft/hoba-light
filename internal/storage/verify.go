package storage

import (
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

type verifiedBlob struct {
	size int64
	err  error
}
type verifier struct {
	unverified                                                            int
	uncheckedSessions                                                     int
	recovery                                                              map[string]recoveryCandidate
	recoveryBlobs                                                         map[string]recoveryBlob
	searched                                                              map[string]bool
	store                                                                 *Storage
	out                                                                   io.Writer
	writeErr                                                              error
	checked                                                               map[string]bool
	blobs                                                                 map[string]verifiedBlob
	sessions, files, blobCount, damaged, incomplete, issues, backupErrors int
}

func (v *verifier) print(format string, args ...any) {
	if v.writeErr == nil {
		_, v.writeErr = fmt.Fprintf(v.out, format, args...)
	}
}
func (v *verifier) issue(context string, err error) {
	if objectcrypto.Unverified(err) {
		v.unverified++
		v.print("Unverified %s: %s\n", browserText(context), browserText(err.Error()))
		return
	}
	v.issues++
	v.print("Error %s: %s\n", browserText(context), browserText(err.Error()))
}
func (v *verifier) mark(id string) {
	if v.checked[id] {
		return
	}
	v.checked[id] = true
	switch id[64] {
	case 'S':
		v.sessions++
	case 'F':
		v.files++
	case 'B':
		v.blobCount++
	}
	v.store.reportErrors("Verify", len(v.checked), -1, id, v.issues)
}
func (s *Storage) regularObject(id string) error {
	if !validObjectID(id) {
		return fmt.Errorf("invalid object reference %q", id)
	}
	// Scoped verification must reject symlinks too, without relying on inventory.
	bucket := path.Dir(objectKey(id))
	info, err := s.backend.Inspect(bucket)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("object bucket is not a real directory")
	}
	info, err = s.backend.Inspect(objectKey(id))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("object is not a regular file")
	}
	return nil
}
func (v *verifier) inspectBlob(id string) verifiedBlob {
	if result, ok := v.blobs[id]; ok {
		return result
	}
	result := verifiedBlob{}
	result.size, result.err = v.store.checkActiveRecoveryBlob(id)
	v.blobs[id] = result
	return result
}
func (v *verifier) blob(id string) verifiedBlob {
	if validID(id, 'B') {
		v.mark(id)
	}
	result := v.inspectBlob(id)
	if _, planned := v.recovery[id]; result.err != nil && !planned {
		v.findTrash(id, 'B', nil)
	}
	return result
}
func fileIdentityErrors(f File) []error {
	var errs []error
	if f.Size < 0 {
		errs = append(errs, errors.New("negative file size"))
	}
	if _, err := model.HistoryPath(f.Path); err != nil {
		errs = append(errs, fmt.Errorf("invalid file path: %w", err))
	}
	if f.Modified != "" || f.Error == "" {
		if _, err := time.Parse(time.RFC3339Nano, f.Modified); err != nil {
			errs = append(errs, fmt.Errorf("invalid modification time: %w", err))
		}
	}
	if f.Created != nil {
		if _, err := time.Parse(time.RFC3339Nano, *f.Created); err != nil {
			errs = append(errs, fmt.Errorf("invalid creation time: %w", err))
		}
	}
	return errs
}
func (v *verifier) file(id, scope string) (File, bool) {
	var f File
	if !validID(id, 'F') {
		v.issue(scope, fmt.Errorf("invalid file reference %q", id))
		return f, false
	}
	v.mark(id)
	label := scope + " file " + id
	if err := v.metadata(id, 'F', &f); err != nil {
		v.issue(label, err)
		return f, false
	}
	for _, err := range fileIdentityErrors(f) {
		v.issue(label, err)
	}
	if f.Error != "" {
		v.backupErrors++
		v.print("Backup error %s %s: %s\n", browserText(label), browserText(f.Path), browserText(f.Error))
		return f, true
	}
	for _, chunk := range f.ContentChunks() {
		b := v.blob(chunk.Blob)
		if b.err != nil {
			v.issue(label+" blob "+chunk.Blob, b.err)
		} else if b.size != chunk.Size {
			v.issue(label, fmt.Errorf("size mismatch: metadata %d bytes, blob %d bytes", chunk.Size, b.size))
		}
	}
	return f, true
}
func (v *verifier) session(id string) {
	v.mark(id)
	startIssues, startBackup := v.issues, v.backupErrors
	startUnverified := v.unverified
	var session Session
	err := v.metadata(id, 'S', &session)
	if err != nil {
		v.issue("session "+id, err)
	} else {
		if _, err = time.Parse(time.RFC3339Nano, session.Started); err != nil {
			v.issue("session "+id, fmt.Errorf("invalid start time: %w", err))
		}
		if len(session.Sources) == 0 {
			if _, err = model.HistoryPath(session.Directory); err != nil {
				v.issue("session "+id, fmt.Errorf("invalid source directory: %w", err))
			}
		}
		for _, source := range session.Sources {
			if _, err = model.HistoryPath(source.Path); err != nil {
				v.issue("session "+id, fmt.Errorf("invalid source path: %w", err))
			}
		}
		for _, message := range session.Errors {
			v.backupErrors++
			v.print("Backup error session %s: %s\n", id, browserText(message))
		}
		seen := make(map[string]bool)
		for _, fid := range session.Files {
			if v.writeErr != nil {
				return
			}
			f, readable := v.file(fid, "session "+id)
			if !readable {
				continue
			}
			rel, e := session.SessionPath(f.Path)
			if e != nil {
				v.issue("session "+id+" file "+fid, e)
				continue
			}
			if seen[rel] {
				v.issue("session "+id, fmt.Errorf("duplicate path %q", rel))
			}
			seen[rel] = true
		}
		for rel := range seen {
			for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
				if seen[parent] {
					v.issue("session "+id, fmt.Errorf("file/directory path conflict: %q and %q", parent, rel))
				}
			}
		}
	}
	status := "OK"
	if v.issues > startIssues {
		v.damaged++
		status = "DAMAGED"
	} else if v.unverified > startUnverified {
		v.uncheckedSessions++
		status = "UNVERIFIED"
	} else if session.CompletionStatus() == sessionFailed {
		if v.backupErrors == startBackup {
			v.backupErrors++
			v.print("Backup error session %s: session failed\n", id)
		}
		v.incomplete++
		status = "FAILED"
	} else if v.backupErrors > startBackup {
		v.incomplete++
		status = "INCOMPLETE"
	}
	v.print("Session %.8s %s  %s\n", id, status, browserText(session.Directory))
}

// Objects are authoritative; references provide hints for missing session roots.
// The maintenance lock prevents backup/deletion/GC from changing the graph.
func (s *Storage) verify(args []string, out io.Writer) error {
	repair := false
	var selected []string
	for _, a := range args {
		if a == "--repair" {
			repair = true
		} else if strings.HasPrefix(a, "-") {
			return errors.New("usage: verify [--repair] [session-hash]")
		} else {
			selected = append(selected, a)
		}
	}
	if len(selected) > 1 {
		return errors.New("usage: verify [--repair] [session-hash]")
	}
	release, err := s.beginMaintenance("verify")
	if err != nil {
		return err
	}
	defer release()
	v := newVerifier(s, out)
	err = v.run(selected)
	if !repair || v.writeErr != nil || len(v.recovery) == 0 || v.unverified > 0 {
		return err
	}
	var repairErrors []error
	for _, id := range recoveryOrder(v.recovery) {
		candidate := v.recovery[id]
		if e := s.repairObject(id, candidate); e != nil {
			v.print("Repair failed %s: %s\n", id, browserText(e.Error()))
			repairErrors = append(repairErrors, e)
		} else {
			v.print("Repaired %s from %s\n", id, browserText(candidate.source))
		}
		if v.writeErr != nil {
			return v.writeErr
		}
	}
	v.print("Rechecking repaired storage\n")
	return errors.Join(append(repairErrors, newVerifier(s, out).run(selected))...)
}
func recoveryOrder(candidates map[string]recoveryCandidate) []string {
	ids := make([]string, 0, len(candidates))
	for id := range candidates {
		ids = append(ids, id)
	}
	// Blob prerequisites must be installed before their file metadata.
	sort.Slice(ids, func(i, j int) bool {
		if ids[i][64] != ids[j][64] {
			return ids[i][64] < ids[j][64]
		}
		return ids[i] < ids[j]
	})
	return ids
}

func newVerifier(s *Storage, out io.Writer) *verifier {
	return &verifier{
		store: s, out: out, checked: map[string]bool{}, blobs: map[string]verifiedBlob{},
		recovery: map[string]recoveryCandidate{}, recoveryBlobs: map[string]recoveryBlob{}, searched: map[string]bool{},
	}
}
func (v *verifier) run(args []string) error {
	s := v.store
	var err error
	if len(args) == 1 {
		id, err := v.resolveSession(args[0])
		if err != nil {
			return err
		}
		v.session(id)
	} else {
		err = s.walkObjects(func(id string, walkErr error) error {
			if v.writeErr != nil {
				return v.writeErr
			}
			if walkErr != nil {
				v.issue(id, walkErr)
				return nil
			}
			// Sessions are always visited so shared failures identify every affected root.
			if validID(id, 'S') {
				v.session(id)
			} else if !v.checked[id] {
				if validID(id, 'F') {
					v.file(id, "object")
				} else {
					b := v.blob(id)
					if b.err != nil {
						v.issue("blob "+id, b.err)
					}
				}
			}
			return v.writeErr
		})
		if err != nil {
			v.issue("inventory", err)
		}
	}
	s.reportErrors("Verify", len(v.checked), len(v.checked), "", v.issues)
	label := "Verified"
	if v.unverified > 0 {
		label = "Visited"
	}
	v.print("%s: %d sessions, %d file objects, %d blobs\n", label, v.sessions, v.files, v.blobCount)
	v.print("Sessions: %d OK, %d damaged, %d incomplete\n", v.sessions-v.damaged-v.incomplete-v.uncheckedSessions, v.damaged, v.incomplete)
	v.print("Result: %d integrity issues, %d backup errors\n", v.issues, v.backupErrors)
	if v.unverified > 0 {
		v.print("Unverified: %d objects/branches, %d sessions; verification incomplete\n", v.unverified, v.uncheckedSessions)
	}
	v.print("Recoverable: %d objects (use --repair to restore)\n", len(v.recovery))
	if v.writeErr != nil {
		return v.writeErr
	}
	if v.unverified > 0 {
		return fmt.Errorf("verification incomplete: %d unverified objects/branches, %d integrity issues, %d backup errors", v.unverified, v.issues, v.backupErrors)
	}
	if v.issues > 0 || v.backupErrors > 0 {
		return fmt.Errorf("verification failed: %d integrity issues, %d backup errors", v.issues, v.backupErrors)
	}
	return nil
}
