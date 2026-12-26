package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func seed(t *testing.T, st *Store) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.AppendAudit(AuditEntry{Action: "user.create", TargetName: "alice", Summary: "seeded"}))
	must(st.AppendAudit(AuditEntry{Action: "policy.set"}))
	_, err := st.SavePolicyVersion(PolicyVersion{Source: "ui", Mode: "database", Content: `{"acls":[]}`, Hash: "h1"})
	must(err)
	must(st.SaveExtraRecordsVersion(`[]`))
	must(st.SetKeyLabel("7", "laptop key"))
	must(st.AppendHandoff(Handoff{AuthID: "hskey-authreq-abc…", Kind: "register", UserName: "alice", Status: "ok"}))
	must(st.ReplaceRuleMeta([]RuleMeta{{Fingerprint: "fp1", Name: "allow all", Enabled: true}}))
	must(st.SetKV("some.setting", "value"))
	must(st.SetKV("auth.credential_fingerprint", "password:SECRET-BCRYPT"))
}

func TestBackupLeavesOutSessionsAndCredential(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seed(t, st)
	token, _, err := st.CreateSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "backup.db")
	if err := st.BackupTo(out, "9.9.9"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	// Nowhere in the file, free pages included.
	if bytes.Contains(raw, []byte("SECRET-BCRYPT")) {
		t.Error("the backup holds the credential fingerprint")
	}
	if bytes.Contains(raw, []byte(hashToken(token))) {
		t.Error("the backup holds a session's token hash")
	}
	for _, leftover := range []string{out + "-wal", out + "-shm", out + "-journal"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Errorf("%s was left beside the backup", filepath.Base(leftover))
		}
	}
	if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 {
		t.Errorf("backup has mode %o, want 600", fi.Mode().Perm())
	}

	info, err := InspectBackup(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.AppVersion != "9.9.9" || info.CreatedAt == "" {
		t.Errorf("backup does not describe itself: %+v", info)
	}
	want := map[string]int64{"audit_log": 2, "policy_versions": 1, "extra_records_versions": 1,
		"key_labels": 1, "registration_handoffs": 1, "acl_rule_meta": 1, "kv": 1}
	for table, n := range want {
		if info.Rows[table] != n {
			t.Errorf("%s: %d rows in the backup, want %d", table, info.Rows[table], n)
		}
	}

	// The session that made the backup still works afterwards.
	if s, err := st.GetSession(token, time.Hour, time.Hour); err != nil || s == nil {
		t.Errorf("the live session was lost: %v", err)
	}
}

func TestRestoreReplacesHistoryAndKeepsSessions(t *testing.T) {
	src, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seed(t, src)
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := src.BackupTo(backup, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	src.Close()

	// Another installation, with history of its own and someone logged in.
	dst, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.AppendAudit(AuditEntry{Action: "only.here"}); err != nil {
		t.Fatal(err)
	}
	if err := dst.SetKV("auth.credential_fingerprint", "hash:mine"); err != nil {
		t.Fatal(err)
	}
	if err := dst.SetKV("only.here", "x"); err != nil {
		t.Fatal(err)
	}
	token, _, err := dst.CreateSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	info, err := dst.RestoreFrom(backup)
	if err != nil {
		t.Fatal(err)
	}
	if info.Rows["audit_log"] != 2 {
		t.Errorf("restore reports %d audit rows, want 2", info.Rows["audit_log"])
	}

	entries, err := dst.ListAudit(AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("audit log has %d entries after the restore, want the backup's 2", len(entries))
	}
	for _, e := range entries {
		if e.Action == "only.here" {
			t.Error("history from before the restore is still there")
		}
	}
	if labels, _ := dst.KeyLabels(); labels["7"] != "laptop key" {
		t.Errorf("key labels not restored: %v", labels)
	}
	if meta, _ := dst.ListRuleMeta(); len(meta) != 1 || meta[0].Name != "allow all" {
		t.Errorf("rule names not restored: %+v", meta)
	}
	if versions, _ := dst.ListPolicyVersions(10); len(versions) != 1 {
		t.Errorf("policy history not restored: %d versions", len(versions))
	}
	if v, _ := dst.GetKV("some.setting"); v != "value" {
		t.Errorf("settings not restored: %q", v)
	}
	if v, _ := dst.GetKV("only.here"); v != "" {
		t.Errorf("a setting from before the restore survived: %q", v)
	}
	// What must stay as it was.
	if v, _ := dst.GetKV("auth.credential_fingerprint"); v != "hash:mine" {
		t.Errorf("the credential fingerprint was touched: %q", v)
	}
	if v, _ := dst.GetKV("backup.format"); v != "" {
		t.Errorf("the backup's own notes were imported: %q", v)
	}
	if s, err := dst.GetSession(token, time.Hour, time.Hour); err != nil || s == nil {
		t.Errorf("the session of whoever restored was lost: %v", err)
	}
	// New entries still get an ID after the restored ones.
	if err := dst.AppendAudit(AuditEntry{Action: "after.restore"}); err != nil {
		t.Fatalf("writing after a restore: %v", err)
	}
}

func TestRestoreRefusesOtherFiles(t *testing.T) {
	dst, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	seed(t, dst)
	dir := t.TempDir()

	notSQLite := filepath.Join(dir, "text.db")
	os.WriteFile(notSQLite, []byte("this is not a database"), 0o600)

	other := filepath.Join(dir, "other.db")
	db, err := sql.Open("sqlite", other)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE something (x TEXT)`)
	db.Close()

	// A file that dresses a view up as one of our tables.
	tricky := filepath.Join(dir, "tricky.db")
	db, err = sql.Open("sqlite", tricky)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE real_audit (id INTEGER, ts INTEGER, action TEXT)`,
		`CREATE VIEW audit_log AS SELECT * FROM real_audit`,
		`CREATE TABLE policy_versions (id INTEGER)`,
		`CREATE TABLE kv (k TEXT, v TEXT)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	for name, path := range map[string]string{"not SQLite": notSQLite, "another database": other,
		"a view in place of a table": tricky, "a missing file": filepath.Join(dir, "nope.db")} {
		if _, err := dst.RestoreFrom(path); !errors.Is(err, ErrNotABackup) {
			t.Errorf("%s: got %v, want ErrNotABackup", name, err)
		}
	}
	// Nothing was lost by the refusals.
	if entries, _ := dst.ListAudit(AuditFilter{}); len(entries) != 2 {
		t.Errorf("a refused restore changed the audit log: %d entries", len(entries))
	}
}

// A backup made by an older version lacks tables and columns added since.
func TestRestoreFromOlderSchema(t *testing.T) {
	old := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", old)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE audit_log (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, action TEXT NOT NULL)`,
		`CREATE TABLE policy_versions (id INTEGER PRIMARY KEY AUTOINCREMENT, saved_at INTEGER NOT NULL, source TEXT NOT NULL, content TEXT NOT NULL, content_hash TEXT NOT NULL)`,
		`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
		`INSERT INTO audit_log (ts, action) VALUES (1700000000, 'old.entry')`,
		`INSERT INTO policy_versions (saved_at, source, content, content_hash) VALUES (1700000000, 'ui', '{}', 'h')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	dst, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	seed(t, dst)
	if _, err := dst.RestoreFrom(old); err != nil {
		t.Fatal(err)
	}
	entries, _ := dst.ListAudit(AuditFilter{})
	if len(entries) != 1 || entries[0].Action != "old.entry" || entries[0].Outcome != "ok" {
		t.Errorf("old audit log not restored with defaults: %+v", entries)
	}
	// A table the old backup does not have is left as it is.
	if labels, _ := dst.KeyLabels(); labels["7"] != "laptop key" {
		t.Errorf("a table missing from the backup was emptied: %v", labels)
	}
}
