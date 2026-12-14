package agent

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// The index is disposable. Only the object API is authoritative for restores.
// Paths and file identities are shared across snapshots. Membership rows use
// integer keys and preserve the original order of each session's file IDs.
const indexSchema = `
CREATE TABLE IF NOT EXISTS sessions (
 sid INTEGER PRIMARY KEY, hash TEXT UNIQUE NOT NULL, header BLOB NOT NULL,
 count INTEGER NOT NULL DEFAULT -1);
CREATE TABLE IF NOT EXISTS objects (
 oid INTEGER PRIMARY KEY, hash TEXT UNIQUE NOT NULL, original TEXT NOT NULL,
 size INTEGER NOT NULL, failed INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS paths (
 pid INTEGER PRIMARY KEY, parent TEXT NOT NULL, name TEXT NOT NULL, UNIQUE(parent,name));
CREATE TABLE IF NOT EXISTS entries (
 sid INTEGER NOT NULL, pid INTEGER NOT NULL, oid INTEGER, position INTEGER,
 PRIMARY KEY(sid,pid)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS listing ON entries(sid,position);
PRAGMA user_version=1;`

// Reuse a connection for the lifetime of a configured client. Standalone
// agents without a lifecycle owner use short-lived connections.
type indexHandle struct {
	*sql.DB
	shared bool
}

func (h *indexHandle) Close() error {
	if h.shared {
		return nil
	}
	return h.DB.Close()
}
func (s *Agent) openIndex() (*indexHandle, error) {
	if s.index != nil {
		db, err := s.index()
		return &indexHandle{db, true}, err
	}
	db, err := s.connectIndex()
	return &indexHandle{db, false}, err
}
func (s *Agent) connectIndex() (*sql.DB, error) {
	if s.cacheDir == "" {
		return nil, os.ErrNotExist
	}
	if err := os.MkdirAll(s.cacheDir, 0700); err != nil {
		return nil, err
	}
	name := filepath.Join(s.cacheDir, "index.sqlite")
	if info, err := os.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid cache file %s", name)
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	dsn := name
	if strings.ContainsAny(name, "?#") {
		dsn = (&url.URL{Scheme: "file", Path: filepath.ToSlash(name)}).String()
	}
	db, err := sql.Open("sqlite", dsn+"?_pragma=busy_timeout(3000)&_pragma=trusted_schema(0)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil {
		switch version {
		case 0:
			_, err = db.Exec(indexSchema)
		case 1:
		default:
			err = fmt.Errorf("unsupported cache format %d", version)
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

type indexSummary struct {
	Session
	Bytes  int64
	Failed int
}

func (s *Agent) cachedSummary(id string) (Reference, tableStats, bool) {
	db, err := s.openIndex()
	if err != nil {
		return Reference{}, tableStats{}, false
	}
	defer db.Close()
	var data []byte
	var n int
	var h indexSummary
	if db.QueryRow("SELECT header,count FROM sessions WHERE hash=? AND count>=0", id).Scan(&data, &n) != nil || json.Unmarshal(data, &h) != nil {
		return Reference{}, tableStats{}, false
	}
	if _, err := time.Parse(time.RFC3339Nano, h.Started); err != nil {
		return Reference{}, tableStats{}, false
	}
	return cacheHeader(id, h.Session), numericStats(n, h.Failed, h.Bytes), true
}

func cacheHeader(id string, session Session) Reference {
	return Reference{Client: session.Client, Version: session.Version, Session: id, Started: session.Started, Directory: session.Directory, Status: session.CompletionStatus(), Comment: session.Comment, Errors: session.Errors, Format: referenceFormat}
}

func loadHeader(q interface{ QueryRow(string, ...any) *sql.Row }, id string) (Session, int, error) {
	var data []byte
	var count int
	var session Session
	if err := q.QueryRow("SELECT header,count FROM sessions WHERE hash=?", id).Scan(&data, &count); err != nil {
		return session, 0, err
	}
	if err := json.Unmarshal(data, &session); err != nil {
		return session, 0, err
	}
	_, err := time.Parse(time.RFC3339Nano, session.Started)
	return session, count, err
}

func (s *Agent) browseSessionHeader(id string) (Reference, Session, bool) {
	db, err := s.openIndex()
	if err != nil {
		return Reference{}, Session{}, false
	}
	defer db.Close()
	session, _, err := loadHeader(db, id)
	return cacheHeader(id, session), session, err == nil
}
func (s *Agent) saveBrowseHeader(ref Reference, session Session) {
	session.Files = nil
	data, err := json.Marshal(session)
	if err != nil {
		return
	}
	db, err := s.openIndex()
	if err != nil {
		return
	}
	defer db.Close()
	var exists int
	if db.QueryRow("SELECT 1 FROM sessions WHERE hash=?", ref.Session).Scan(&exists) == nil {
		return
	}
	_, _ = db.Exec("INSERT OR IGNORE INTO sessions(hash,header) VALUES(?,?)", ref.Session, data)
}

func (s *Agent) cachedReference(id string) (Reference, bool) {
	db, err := s.openIndex()
	if err != nil {
		return Reference{}, false
	}
	defer db.Close()
	return indexedReference(db.DB, id)
}

func indexedReference(db *sql.DB, id string) (Reference, bool) {
	tx, err := db.Begin()
	if err != nil {
		return Reference{}, false
	}
	defer tx.Rollback()
	session, count, err := loadHeader(tx, id)
	if err != nil || count < 0 {
		return Reference{}, false
	}
	rows, err := tx.Query(`SELECT p.parent,p.name,o.hash,o.size,o.failed FROM entries e
 JOIN paths p ON e.pid=p.pid JOIN objects o ON e.oid=o.oid
 WHERE e.sid=(SELECT sid FROM sessions WHERE hash=?) ORDER BY e.position`, id)
	if err != nil {
		return Reference{}, false
	}
	defer rows.Close()
	files := []ReferenceFile{}
	for rows.Next() {
		var f ReferenceFile
		var parent, name string
		if rows.Scan(&parent, &name, &f.ID, &f.Size, &f.Failed) != nil {
			return Reference{}, false
		}
		f.Path = path.Join(parent, name)
		files = append(files, f)
	}
	ref := cacheHeader(id, session)
	ref.Files = &files
	return ref, rows.Err() == nil && len(files) == count && validReferenceListing(ref)
}

const saveObjectSQL = `INSERT INTO objects(hash,original,size,failed) VALUES(?,?,?,?)
 ON CONFLICT(hash) DO UPDATE SET original=excluded.original,size=excluded.size,failed=excluded.failed
 WHERE original!=excluded.original OR size!=excluded.size OR failed!=excluded.failed`

func (s *Agent) saveListing(ref Reference, session Session) error {
	if s.cacheDir == "" {
		return nil
	}
	if !validReferenceListing(ref) {
		return errors.New("invalid session listing")
	}
	session.Files = nil
	var summary indexSummary
	summary.Session = session
	for _, f := range *ref.Files {
		summary.Bytes += f.Size
		if f.Failed {
			summary.Failed++
		}
	}
	header, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	db, err := s.openIndex()
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sid int64
	err = tx.QueryRow(`INSERT INTO sessions(hash,header,count) VALUES(?,?,?)
 ON CONFLICT(hash) DO UPDATE SET header=excluded.header,count=excluded.count RETURNING sid`, ref.Session, header, len(*ref.Files)).Scan(&sid)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM entries WHERE sid=?", sid); err != nil {
		return err
	}
	file, err := tx.Prepare(saveObjectSQL)
	if err != nil {
		return err
	}
	defer file.Close()
	node, err := tx.Prepare("INSERT OR IGNORE INTO paths(parent,name) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer node.Close()
	link, err := tx.Prepare(`INSERT INTO entries(sid,pid,oid,position)
 VALUES(?,(SELECT pid FROM paths WHERE parent=? AND name=?),(SELECT oid FROM objects WHERE hash=?),?)`)
	if err != nil {
		return err
	}
	defer link.Close()
	dirs := map[string]bool{}
	for i, f := range *ref.Files {
		original, ok := session.OriginalPath(f.Path)
		if !ok {
			return errors.New("invalid cached path")
		}
		if _, err = file.Exec(f.ID, original, f.Size, f.Failed); err != nil {
			return err
		}
		name := f.Path
		var object, position any = f.ID, i
		for name != "" {
			parent, base := browseParent(name), path.Base(name)
			if _, err = node.Exec(parent, base); err != nil {
				return err
			}
			if _, err = link.Exec(sid, parent, base, object, position); err != nil {
				return err
			}
			if dirs[parent] {
				break
			}
			dirs[parent] = true
			name, object, position = parent, nil, nil
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, f := range *ref.Files {
		s.pendingFiles.Delete(f.ID)
	}
	return nil
}

// Cache only validated file metadata. Never use these rows to serve bytes.
func (s *Agent) rememberFile(id string, f Identity) {
	if s.cacheDir == "" {
		return
	}
	s.pendingFiles.Store(id, ReferenceFile{ID: id, Path: f.Path, Size: f.Size, Failed: f.Error != ""})
}
func (s *Agent) flushFiles() {
	var pending []ReferenceFile
	s.pendingFiles.Range(func(k, v any) bool { pending = append(pending, v.(ReferenceFile)); return true })
	if len(pending) == 0 {
		return
	}
	db, err := s.openIndex()
	if err != nil {
		return
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(saveObjectSQL)
	if err != nil {
		return
	}
	defer stmt.Close()
	for _, f := range pending {
		if _, err = stmt.Exec(f.ID, f.Path, f.Size, f.Failed); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

func (s *Agent) pruneIndex(stale []string) error {
	if len(stale) == 0 {
		return nil
	}
	db, err := s.openIndex()
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range stale {
		if _, err = tx.Exec("DELETE FROM entries WHERE sid=(SELECT sid FROM sessions WHERE hash=?)", id); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM sessions WHERE hash=?", id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM objects WHERE oid NOT IN (SELECT oid FROM entries WHERE oid IS NOT NULL);
 DELETE FROM paths WHERE pid NOT IN (SELECT pid FROM entries)`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Agent) indexedIDs() ([]string, error) {
	if s.cacheDir == "" {
		return nil, nil
	}
	db, err := s.openIndex()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT hash FROM sessions")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
