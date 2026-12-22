package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The database and its write-ahead files are readable by their owner only,
// whether Open creates them or finds them from an older version.
func TestDatabaseFilesAreOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix file modes")
	}
	check := func(dir string) {
		t.Helper()
		seen := 0
		for _, name := range []string{"headcontrol.db", "headcontrol.db-wal", "headcontrol.db-shm"} {
			fi, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				continue // SQLite removes the write-ahead files when it can
			}
			seen++
			if got := fi.Mode().Perm(); got != 0o600 {
				t.Errorf("%s has mode %o, want 600", name, got)
			}
		}
		if seen == 0 {
			t.Fatal("no database file found")
		}
	}

	fresh := t.TempDir()
	st, err := Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AppendAudit(AuditEntry{Action: "test"}); err != nil {
		t.Fatal(err)
	}
	check(fresh)
	st.Close()

	// Files left world-readable by an older version are tightened.
	for _, name := range []string{"headcontrol.db", "headcontrol.db-wal", "headcontrol.db-shm"} {
		p := filepath.Join(fresh, name)
		if _, err := os.Stat(p); err == nil {
			if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	st, err = Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AppendAudit(AuditEntry{Action: "test"}); err != nil {
		t.Fatal(err)
	}
	check(fresh)
	entries, err := st.ListAudit(AuditFilter{})
	if err != nil || len(entries) != 2 {
		t.Fatalf("the data did not survive: %d entries, %v", len(entries), err)
	}
}
