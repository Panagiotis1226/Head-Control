// Package store persists Head-Control's UI-local state in SQLite: admin
// sessions, the audit log of UI actions, ACL policy version history, DNS
// extra-records history, pre-auth key labels, registration handoffs, and a
// small kv table. None of this is tailnet state — losing the database never
// loses headscale data.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  csrf_token TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS audit_log (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  ts          INTEGER NOT NULL,
  action      TEXT NOT NULL,
  target_type TEXT NOT NULL DEFAULT '',
  target_id   TEXT NOT NULL DEFAULT '',
  target_name TEXT NOT NULL DEFAULT '',
  summary     TEXT NOT NULL DEFAULT '',
  outcome     TEXT NOT NULL DEFAULT 'ok',
  error       TEXT NOT NULL DEFAULT '',
  cli         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS audit_log_ts ON audit_log(ts);
CREATE TABLE IF NOT EXISTS policy_versions (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  saved_at     INTEGER NOT NULL,
  source       TEXT NOT NULL,             -- 'ui' | 'external-snapshot'
  mode         TEXT NOT NULL DEFAULT '',  -- 'database' | 'file'
  content      TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  comment      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS policy_versions_hash ON policy_versions(content_hash);
CREATE TABLE IF NOT EXISTS extra_records_versions (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  saved_at     INTEGER NOT NULL,
  content      TEXT NOT NULL,
  content_hash TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS key_labels (
  key_id TEXT PRIMARY KEY,
  label  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS registration_handoffs (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  ts        INTEGER NOT NULL,
  auth_id   TEXT NOT NULL,
  kind      TEXT NOT NULL,   -- 'register' | 'approve' | 'reject'
  user_name TEXT NOT NULL DEFAULT '',
  status    TEXT NOT NULL,   -- 'ok' | 'failed'
  detail    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS kv (
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS acl_rule_meta (
  fingerprint TEXT PRIMARY KEY,           -- sha256 of the canonical rule JSON
  name        TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  enabled     INTEGER NOT NULL DEFAULT 1, -- 0 = removed from the live policy, kept here
  rule_json   TEXT NOT NULL DEFAULT '',   -- canonical rule JSON (needed to re-enable)
  position    INTEGER NOT NULL DEFAULT 0, -- index in the combined enabled+disabled list
  updated_at  INTEGER NOT NULL
);
`

// Open opens (creating if needed) the database in dataDir.
func Open(dataDir string) (*Store, error) {
	// SQLite reports permission problems only on first write, as the opaque
	// "unable to open database file (14)". Probe writability up front so a
	// root-owned /data volume produces an actionable error instead.
	if probe, err := os.CreateTemp(dataDir, ".probe-*"); err != nil {
		return nil, fmt.Errorf(
			"the data directory %s is not writable by this process (uid %d): %v — "+
				"if it is a Docker volume created by an older image, fix its ownership once with: "+
				"docker run --rm -v <volume-name>:/data alpine chown 65532:65532 /data",
			dataDir, os.Getuid(), err)
	} else {
		probe.Close()
		os.Remove(probe.Name())
	}

	path := filepath.Join(dataDir, "headcontrol.db")
	if err := restrictDBFiles(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		return nil, fmt.Errorf("opening sqlite db: %w", err)
	}
	// modernc/sqlite is single-writer; avoid SQLITE_BUSY churn.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrating schema: %w", err)
	}
	// The write-ahead files exist from here on; SQLite gives them the
	// database's mode, this makes sure of it.
	if err := restrictDBFiles(path); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// dbFileMode is owner-only: the database holds the audit log, the policy
// history and the sessions' CSRF tokens. With a bind mount the files are
// otherwise readable by every user of the host.
const dbFileMode = 0o600

// restrictDBFiles creates the database file owner-only if it is not there
// yet, and sets the database and its write-ahead files to that mode. A file
// that cannot be changed (owned by someone else) is left as it is: the
// database still opens, or fails with SQLite's own error.
func restrictDBFiles(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, dbFileMode)
	if err != nil {
		return fmt.Errorf("creating the database file %s: %w", path, err)
	}
	f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(p, dbFileMode) // missing or not ours: nothing to do
	}
	return nil
}

// OpenMemory opens an in-memory store for tests.
func OpenMemory() (*Store, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func now() int64 { return time.Now().Unix() }

// ---- kv ----

// GetKV returns the value for k, or "" if unset.
func (s *Store) GetKV(k string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetKV stores k=v.
func (s *Store) SetKV(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO kv (k, v) VALUES (?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}
