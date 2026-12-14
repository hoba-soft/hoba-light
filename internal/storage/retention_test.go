package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/model"
)

func seedRetentionSession(t *testing.T, s *Storage, file string, started time.Time, contents string, single bool) string {
	t.Helper()
	writeFile(t, file, []byte(contents))
	must(t, os.Chtimes(file, started, started))
	info, err := os.Stat(file)
	must(t, err)
	fid, err := s.backupFile(file, info)
	must(t, err)
	session := Session{Directory: portable(filepath.Dir(file)), Started: timestamp(started), Files: []string{fid}, Status: sessionCompleted}
	if single {
		session.Source = portable(file)
	}
	data, err := encode(session)
	must(t, err)
	id := hash(data) + "S"
	must(t, s.put(id, data))
	return id
}
func retentionObjectIDs(t *testing.T, s *Storage) []string {
	t.Helper()
	var ids []string
	must(t, s.walkObjects(func(id string, err error) error {
		if err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	}))
	return ids
}
func plannedExpirations(s *Storage, now time.Time) ([]retentionSession, error) {
	plan, err := s.planGC(now)
	if err != nil {
		return nil, err
	}
	return plan.expired, nil
}

func TestRetentionRules(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	a := filepath.Join(root, "a", "file")
	b := filepath.Join(root, "b", "file")
	newest := seedRetentionSession(t, s, a, now.Add(-time.Hour), "newest", false)
	dayKept := seedRetentionSession(t, s, a, now.Add(-25*time.Hour), "within days", false)
	old := seedRetentionSession(t, s, a, now.Add(-72*time.Hour), "old", false)
	countKept := seedRetentionSession(t, s, b, now.Add(-10*24*time.Hour), "count kept", false)
	bOld := seedRetentionSession(t, s, b, now.Add(-11*24*time.Hour), "b old", false)
	for _, tc := range []struct {
		policy  Retention
		expired []string
	}{
		{Retention{}, nil},
		{Retention{Days: 2}, []string{old, countKept, bOld}},
		{Retention{Sessions: 1}, []string{old, dayKept, bOld}},
		{Retention{Days: 2, Sessions: 1}, []string{old, bOld}},
	} {
		s.retention = tc.policy
		expired, err := plannedExpirations(s, now)
		must(t, err)
		got := map[string]bool{}
		for _, session := range expired {
			got[session.id] = true
		}
		if len(got) != len(tc.expired) {
			t.Fatalf("%+v: %+v", tc.policy, got)
		}
		for _, id := range tc.expired {
			if !got[id] {
				t.Fatalf("%+v did not expire %s", tc.policy, id)
			}
		}
		if got[newest] {
			t.Fatal("newest source session expired")
		}
	}
}
func TestGCRetentionDryRunAndSharedData(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	a := filepath.Join(root, "a", "file")
	b := filepath.Join(root, "b", "file")
	old := seedRetentionSession(t, s, a, now.Add(-72*time.Hour), "shared data", false)
	keep := seedRetentionSession(t, s, a, now.Add(-time.Hour), "new data", false)
	other := seedRetentionSession(t, s, b, now.Add(-time.Hour), "shared data", false)
	s.retention = Retention{Sessions: 1}
	before := strings.Join(retentionObjectIDs(t, s), ",")
	var out bytes.Buffer
	must(t, s.gcOptions(&out, true, true))
	if !strings.Contains(out.String(), "Would delete session "+old) || strings.Join(retentionObjectIDs(t, s), ",") != before {
		t.Fatal("dry-run changed data or omitted plan", out.String())
	}
	refs, err := s.sessionReferences()
	must(t, err)
	if len(refs) != 3 {
		t.Fatal("dry-run deleted references")
	}
	must(t, s.gc(io.Discard))
	if _, err := s.backend.Stat(objectKey(old)); !os.IsNotExist(err) {
		t.Fatal("expired session remained")
	}
	refs, err = s.sessionReferences()
	must(t, err)
	if len(refs) != 2 {
		t.Fatal("expired references remained")
	}
	must(t, s.verify(nil, io.Discard))
	for _, tc := range []struct{ id, contents string }{{keep, "new data"}, {other, "shared data"}} {
		dest := t.TempDir()
		err := s.restoreCommand([]string{tc.id, ".", dest}, true, io.Discard)
		must(t, err)
		if string(readFile(t, filepath.Join(dest, "file"))) != tc.contents {
			t.Fatal("GC lost retained data")
		}
	}
}
func TestRetentionSingleFilesAreSeparateSources(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	first := seedRetentionSession(t, s, filepath.Join(root, "source", "first"), now.Add(-time.Hour), "first", true)
	second := seedRetentionSession(t, s, filepath.Join(root, "source", "second"), now, "second", true)
	s.retention = Retention{Sessions: 1}
	must(t, s.gc(io.Discard))
	for _, id := range []string{first, second} {
		var session Session
		must(t, s.read(id, 'S', &session))
	}
}

func TestSingleSourceRetentionKeepsCompletedSessionsDespiteIncompleteAttempts(t *testing.T) {
	for _, source := range []string{"directory", "file"} {
		t.Run(source, func(t *testing.T) {
			now := time.Now().UTC()
			root := t.TempDir()
			s := newStore(t, filepath.Join(root, "store"))
			file := filepath.Join(root, "source", "file")
			single := source == "file"
			old := seedRetentionSession(t, s, file, now.Add(-6*time.Hour), "restorable", single)
			writeSession := func(age time.Duration, status string, failures []string, files []string) string {
				t.Helper()
				var session Session
				must(t, s.read(old, 'S', &session))
				session.Started = timestamp(now.Add(-age))
				session.Status = status
				session.Errors = failures
				if files != nil {
					session.Files = files
				}
				data, err := encode(session)
				must(t, err)
				id := hash(data) + "S"
				must(t, s.put(id, data))
				return id
			}
			legacyComplete := writeSession(5*time.Hour, "", nil, nil)
			oldPartial := writeSession(4*time.Hour, sessionCompletedWithErrors, []string{"one file failed"}, nil)
			legacyPartial := writeSession(3*time.Hour, "", []string{"no files could be read"}, []string{})
			oldFailed := writeSession(2*time.Hour, sessionFailed, []string{"backup failed"}, []string{})
			newFailed := writeSession(time.Hour, sessionFailed, []string{"backup failed"}, []string{})
			s.retention = Retention{Sessions: 1}
			must(t, s.gc(io.Discard))
			for _, id := range []string{legacyComplete, legacyPartial, newFailed} {
				var session Session
				must(t, s.read(id, 'S', &session))
			}
			for _, id := range []string{old, oldPartial, oldFailed} {
				if _, err := s.backend.Stat(objectKey(id)); !os.IsNotExist(err) {
					t.Fatalf("session %s did not expire in its own quota: %v", id, err)
				}
			}
			dest := t.TempDir()
			must(t, s.restoreCommand([]string{legacyComplete, ".", dest}, true, io.Discard))
			if got := string(readFile(t, filepath.Join(dest, "file"))); got != "restorable" {
				t.Fatalf("restored content = %q", got)
			}
		})
	}
}

func TestRetentionValidatesGraphBeforeDeleting(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	file := filepath.Join(root, "source", "file")
	old := seedRetentionSession(t, s, file, now.Add(-72*time.Hour), "old data", false)
	seedRetentionSession(t, s, file, now, "new data", false)
	_, files, err := s.sessionFiles(old)
	must(t, err)
	must(t, os.Remove(s.object(files[0].metadata.ContentChunks()[0].Blob)))
	s.retention = Retention{Sessions: 1}
	if err := s.gc(io.Discard); err == nil {
		t.Fatal("GC ignored damaged expired session")
	}
	var session Session
	must(t, s.read(old, 'S', &session))
	refs, err := s.sessionReferences()
	must(t, err)
	if len(refs) != 2 {
		t.Fatal("GC pruned before graph validation")
	}
}

func TestRetentionAllExpiredWithoutCache(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	seedRetentionSession(t, s, filepath.Join(root, "source", "file"), now.Add(-72*time.Hour), "expired", false)
	s.retention = Retention{Days: 1}
	must(t, s.gc(io.Discard))
	if len(retentionObjectIDs(t, s)) != 0 {
		t.Fatal("fully expired graph remained")
	}
}
func TestRetentionMalformedSessionAbortsBeforeDeletion(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	id := seedRetentionSession(t, s, filepath.Join(root, "source", "file"), now.Add(-72*time.Hour), "expired", false)
	writeFile(t, s.object(id), []byte("[broken"))
	before := strings.Join(retentionObjectIDs(t, s), ",")
	s.retention = Retention{Days: 1}
	if err := s.gc(io.Discard); err == nil {
		t.Fatal("malformed cleanup plan was accepted")
	}
	if strings.Join(retentionObjectIDs(t, s), ",") != before {
		t.Fatal("GC changed objects before validating reference cleanup")
	}
	if string(readFile(t, s.object(id))) != "[broken" {
		t.Fatal("damaged session changed")
	}
}

func TestCombinedRetentionKeepsEverySourceCovered(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	a := filepath.Join(root, "a", "file")
	b := filepath.Join(root, "b", "file")
	oldA := seedRetentionSession(t, s, a, now.Add(-3*time.Hour), "old", false)
	writeRun := func(started time.Time, statusA, statusB string) string {
		session := Session{Directory: model.SourcesDirectory, Started: timestamp(started), Status: sessionCompleted,
			Files: []string{}, Sources: []model.SessionSource{
				{Path: portable(filepath.Dir(a)), Status: statusA},
				{Path: portable(filepath.Dir(b)), Status: statusB},
			}}
		data, err := encode(session)
		must(t, err)
		id := hash(data) + "S"
		must(t, s.put(id, data))
		return id
	}
	combined := writeRun(now.Add(-2*time.Hour), sessionCompleted, sessionCompleted)
	seedRetentionSession(t, s, a, now.Add(-time.Hour), "new", false)
	writeRun(now, sessionFailed, sessionFailed)
	s.retention = Retention{Sessions: 1}
	expired, err := plannedExpirations(s, now)
	must(t, err)
	if len(expired) != 1 || expired[0].id != oldA {
		t.Fatalf("combined run must preserve the last usable backup for b: %+v", expired)
	}
	seedRetentionSession(t, s, b, now.Add(-time.Minute), "new", false)
	expired, err = plannedExpirations(s, now)
	must(t, err)
	if len(expired) != 2 || expired[0].id != combined && expired[1].id != combined {
		t.Fatalf("combined run should expire once every source has a newer usable snapshot: %+v", expired)
	}
}

func TestCombinedRetentionUsesEachSourcesOwnStatus(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	a := filepath.Join(root, "a", "file")
	b := filepath.Join(root, "b", "file")
	healthyA := seedRetentionSession(t, s, a, now.Add(-5*time.Hour), "keep a", false)
	healthyB := seedRetentionSession(t, s, b, now.Add(-6*time.Hour), "expire b", false)
	writeRun := func(age time.Duration, statusB string) string {
		t.Helper()
		session := Session{
			Directory: model.SourcesDirectory,
			Started:   timestamp(now.Add(-age)),
			Status:    sessionCompletedWithErrors,
			Files:     []string{},
			Sources: []model.SessionSource{
				{Path: portable(filepath.Dir(a)), Status: sessionCompletedWithErrors},
				{Path: portable(filepath.Dir(b)), Status: statusB},
			},
		}
		data, err := encode(session)
		must(t, err)
		id := hash(data) + "S"
		must(t, s.put(id, data))
		return id
	}
	combinedCompleteB := writeRun(4*time.Hour, sessionCompleted)
	oldCombinedPartial := writeRun(3*time.Hour, sessionCompletedWithErrors)
	newCombinedPartial := writeRun(2*time.Hour, sessionCompletedWithErrors)
	combinedFailedB := writeRun(time.Hour, sessionFailed)
	s.retention = Retention{Sessions: 1}
	must(t, s.gc(io.Discard))
	for _, id := range []string{healthyA, combinedCompleteB, newCombinedPartial, combinedFailedB} {
		var session Session
		must(t, s.read(id, 'S', &session))
	}
	for _, id := range []string{healthyB, oldCombinedPartial} {
		if _, err := s.backend.Stat(objectKey(id)); !os.IsNotExist(err) {
			t.Fatalf("session %s did not expire in its source quotas: %v", id, err)
		}
	}
}
