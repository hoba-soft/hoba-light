package storage

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func TestTrashRetention(t *testing.T) {
	s := newStore(t, t.TempDir())
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	id := strings.Repeat("a", 64) + "B"
	dir := filepath.Join(fixtureRoot(s.backend), "trash")
	name := func(days int) string {
		return id + "-trashed-" + now.AddDate(0, 0, -days).Format(trashTimeFormat) + "-1.orphan"
	}
	for _, n := range []string{name(31), name(30), name(1), id + "-legacy.orphan", "unknown.txt"} {
		writeFile(t, filepath.Join(dir, n), []byte("data"))
	}
	n, err := s.expireTrash(now)
	must(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	if _, err := os.Stat(filepath.Join(dir, name(31))); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, n := range []string{name(30), name(1), "unknown.txt", id + "-trashed-" + now.Format(trashTimeFormat) + "-legacy.orphan"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	s.retention.TrashDays = 2
	n, err = s.expireTrash(now)
	must(t, err)
	if n != 1 {
		t.Fatal(n)
	}
}

func TestTrashRemovalDateIgnoresObjectAge(t *testing.T) {
	s := newStore(t, t.TempDir())
	id := strings.Repeat("a", 64) + "B"
	writeFile(t, s.object(id), []byte("old"))
	old := time.Now().AddDate(-1, 0, 0)
	must(t, os.Chtimes(s.object(id), old, old))
	must(t, s.trashObject(id, "orphan"))
	removed, err := s.expireTrash(time.Now())
	must(t, err)
	if removed != 0 {
		t.Fatal("newly trashed old object deleted")
	}
}

type trashOpenCounter struct {
	storageBackend
	opens map[string]int
}

func (b trashOpenCounter) Open(key string) (storageReader, error) {
	b.opens[key]++
	return b.storageBackend.Open(key)
}

func TestGCKeepsAgedRecoveryCopiesOnlyForDamagedReachableBlobs(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, filepath.Join(root, "store"))
	now := time.Now().UTC()
	source := filepath.Join(root, "source")
	for _, content := range []string{"damaged", "healthy", "without-aged-copy"} {
		writeFile(t, filepath.Join(source, content), []byte(content))
	}
	session, err := s.backup(source)
	must(t, err)
	seedRetentionSession(t, s, filepath.Join(root, "expired", "file"), now.AddDate(0, 0, -4), "expired-session", false)
	s.retention = Retention{Days: 2}
	trash := filepath.Join(fixtureRoot(s.backend), "trash")
	damagedID := hash([]byte("damaged")) + "B"
	healthyID := hash([]byte("healthy")) + "B"
	withoutCopyID := hash([]byte("without-aged-copy")) + "B"
	expiredID := hash([]byte("expired-session")) + "B"
	oldCopy := func(id, label string) string {
		return filepath.Join(trash, id+"-trashed-"+now.AddDate(0, 0, -40).Format(trashTimeFormat)+"-"+label+".orphan")
	}
	repair := oldCopy(damagedID, "repair")
	broken := oldCopy(damagedID, "broken")
	healthy := oldCopy(healthyID, "healthy")
	expired := oldCopy(expiredID, "expired")
	unrelated := oldCopy(strings.Repeat("a", 64)+"B", "unrelated")
	writeFile(t, repair, readFile(t, s.object(damagedID)))
	writeFile(t, broken, []byte("damaged trash blob"))
	writeFile(t, healthy, readFile(t, s.object(healthyID)))
	writeFile(t, expired, readFile(t, s.object(expiredID)))
	writeFile(t, unrelated, []byte("unrelated trash blob"))
	writeFile(t, s.object(damagedID), []byte("damaged active blob"))
	writeFile(t, s.object(expiredID), []byte("damaged blob with expired session"))

	backend := s.backend
	for _, dryRun := range []bool{true, false} {
		opens := make(map[string]int)
		s.backend = trashOpenCounter{storageBackend: backend, opens: opens}
		var out strings.Builder
		must(t, s.gcOptions(&out, dryRun, true))
		if strings.Count(out.String(), "Keeping trash copies of "+damagedID+" for repair") != 1 {
			t.Fatal(out.String())
		}
		if opens[objectKey(damagedID)] != 1 || opens[objectKey(healthyID)] != 1 || opens[objectKey(withoutCopyID)] != 0 || opens[objectKey(expiredID)] != 0 {
			t.Fatalf("unexpected active object validation (dry run: %v): %v", dryRun, opens)
		}
		for _, name := range []string{repair, broken} {
			_, err := os.Stat(name)
			must(t, err)
		}
		for _, name := range []string{healthy, expired, unrelated} {
			_, err := os.Stat(name)
			if dryRun {
				must(t, err)
			} else if !os.IsNotExist(err) {
				t.Fatalf("expected %q to expire: %v", name, err)
			}
		}
	}
	s.backend = backend
	must(t, s.verify([]string{"--repair", session}, io.Discard))
	must(t, s.verify([]string{session}, io.Discard))
}

func TestGeneratedConfigOmitsTrashRetentionSetting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	name, err := config.DefaultPath(t.TempDir())
	must(t, err)
	data, err := os.ReadFile(name)
	must(t, err)
	if strings.Contains(string(data), "trash_retention_days:") {
		t.Fatal(string(data))
	}
	c, err := config.LoadAt(name, t.TempDir())
	must(t, err)
	if c.Retention.TrashDays != 30 {
		t.Fatal(c.Retention.TrashDays)
	}
}
