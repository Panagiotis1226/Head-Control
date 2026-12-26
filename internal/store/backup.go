package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// A backup of this database is a copy of it without what must not travel:
// the login sessions, and the fingerprint of the admin credential. Restoring
// one replaces Head-Control's history and labels; it never touches sessions,
// so whoever restores stays logged in.

// backupTables are the tables a backup carries and a restore replaces.
var backupTables = []string{
	"audit_log",
	"policy_versions",
	"extra_records_versions",
	"key_labels",
	"registration_handoffs",
	"acl_rule_meta",
	"kv",
}

const (
	// kv keys with this prefix stay in the database they were made in.
	kvPrivatePrefix = "auth."
	// kv keys with this prefix describe a backup file; they are written into
	// the copy and ignored on restore.
	kvBackupPrefix = "backup."

	backupFormat = "1"
)

// ErrNotABackup is returned for a file that is not a Head-Control database.
var ErrNotABackup = errors.New("not a Head-Control backup")

// BackupTo writes a backup to path, which must not exist yet. The copy is
// consistent even while the database is in use.
func (s *Store) BackupTo(path, appVersion string) error {
	if _, err := s.db.Exec(`VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("copying the database: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	cp, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer cp.Close()
	cp.SetMaxOpenConns(1)
	for _, stmt := range []string{
		// Overwrite what is deleted, so a session token's hash cannot be dug
		// out of the file's free pages.
		`PRAGMA secure_delete = ON`,
		`DELETE FROM sessions`,
		`DELETE FROM kv WHERE k LIKE '` + kvPrivatePrefix + `%'`,
		`DELETE FROM kv WHERE k LIKE '` + kvBackupPrefix + `%'`,
	} {
		if _, err := cp.Exec(stmt); err != nil {
			return fmt.Errorf("preparing the copy: %w", err)
		}
	}
	for k, v := range map[string]string{
		kvBackupPrefix + "format":      backupFormat,
		kvBackupPrefix + "created_at":  time.Now().UTC().Format(time.RFC3339),
		kvBackupPrefix + "app_version": appVersion,
	} {
		if _, err := cp.Exec(`INSERT INTO kv (k, v) VALUES (?, ?)`, k, v); err != nil {
			return fmt.Errorf("preparing the copy: %w", err)
		}
	}
	// One plain file: no write-ahead log beside it, no free pages inside it.
	var mode string
	if err := cp.QueryRow(`PRAGMA journal_mode = DELETE`).Scan(&mode); err != nil {
		return fmt.Errorf("preparing the copy: %w", err)
	}
	if _, err := cp.Exec(`VACUUM`); err != nil {
		return fmt.Errorf("preparing the copy: %w", err)
	}
	return cp.Close()
}

// BackupInfo is what a backup file says about itself.
type BackupInfo struct {
	CreatedAt  string `json:"createdAt,omitempty"`
	AppVersion string `json:"appVersion,omitempty"`
	// Rows is the number of rows per table that a restore would bring.
	Rows map[string]int64 `json:"rows"`
}

// InspectBackup checks that path is a usable Head-Control database and says
// what is in it, without changing anything.
func InspectBackup(path string) (*BackupInfo, error) {
	src, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=trusted_schema(OFF)")
	if err != nil {
		return nil, ErrNotABackup
	}
	defer src.Close()
	src.SetMaxOpenConns(1)

	var check string
	if err := src.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		return nil, fmt.Errorf("%w: the file is not an intact SQLite database", ErrNotABackup)
	}
	present, err := tablesIn(src, "main")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotABackup, err)
	}
	// The tables every version of Head-Control has had.
	for _, need := range []string{"audit_log", "policy_versions", "kv"} {
		if !present[need] {
			return nil, fmt.Errorf("%w: it has no %s table", ErrNotABackup, need)
		}
	}
	info := &BackupInfo{Rows: map[string]int64{}}
	for _, t := range backupTables {
		if !present[t] {
			continue
		}
		q := `SELECT COUNT(*) FROM "` + t + `"`
		if t == "kv" {
			q += ` WHERE k NOT LIKE '` + kvPrivatePrefix + `%' AND k NOT LIKE '` + kvBackupPrefix + `%'`
		}
		var n int64
		if err := src.QueryRow(q).Scan(&n); err != nil {
			return nil, fmt.Errorf("%w: reading %s: %v", ErrNotABackup, t, err)
		}
		info.Rows[t] = n
	}
	_ = src.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvBackupPrefix+"created_at").Scan(&info.CreatedAt)
	_ = src.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvBackupPrefix+"app_version").Scan(&info.AppVersion)
	return info, nil
}

// RestoreFrom replaces the history and labels in this database with those of
// the backup at path. Either everything is replaced or nothing is. Sessions
// and the credential fingerprint are neither read from the file nor changed.
func (s *Store) RestoreFrom(path string) (*BackupInfo, error) {
	info, err := InspectBackup(path)
	if err != nil {
		return nil, err
	}

	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	// The file is someone's upload: views or triggers in it must not be able
	// to run anything of their own.
	if _, err := conn.ExecContext(ctx, `PRAGMA trusted_schema = OFF`); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS src`, path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotABackup, err)
	}
	defer conn.ExecContext(ctx, `DETACH DATABASE src`)

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()

	for _, t := range backupTables {
		if _, ok := info.Rows[t]; !ok {
			continue // a backup of an older version, without this table
		}
		cols, err := commonColumns(ctx, conn, t)
		if err != nil {
			return nil, err
		}
		if len(cols) == 0 {
			continue
		}
		list := `"` + strings.Join(cols, `", "`) + `"`
		del := `DELETE FROM main."` + t + `"`
		ins := `INSERT INTO main."` + t + `" (` + list + `) SELECT ` + list + ` FROM src."` + t + `"`
		if t == "kv" {
			keep := ` WHERE k NOT LIKE '` + kvPrivatePrefix + `%'`
			del += keep
			ins += keep + ` AND k NOT LIKE '` + kvBackupPrefix + `%'`
		}
		if _, err := conn.ExecContext(ctx, del); err != nil {
			return nil, fmt.Errorf("restoring %s: %w", t, err)
		}
		if _, err := conn.ExecContext(ctx, ins); err != nil {
			return nil, fmt.Errorf("restoring %s: %w", t, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return nil, err
	}
	committed = true
	return info, nil
}

// tablesIn lists the real tables (not views) of one attached database.
func tablesIn(db *sql.DB, schema string) (map[string]bool, error) {
	rows, err := db.Query(`SELECT name FROM "` + schema + `".sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// commonColumns are the columns a table has both here and in the attached
// backup, named as this database names them. A backup of an older version
// lacks newer columns; they keep their defaults.
func commonColumns(ctx context.Context, conn *sql.Conn, table string) ([]string, error) {
	read := func(schema string) ([]string, error) {
		rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var cols []string
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return nil, err
			}
			cols = append(cols, c)
		}
		return cols, rows.Err()
	}
	mine, err := read("main")
	if err != nil {
		return nil, err
	}
	theirs, err := read("src")
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, c := range theirs {
		has[c] = true
	}
	var common []string
	for _, c := range mine {
		if has[c] {
			common = append(common, c)
		}
	}
	return common, nil
}
