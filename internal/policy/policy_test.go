package policy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/hsclient/hstest"
	"github.com/panagiotis1226/head-control/internal/store"
)

const testKey = "hskey-api-uipfx-secret"

func newManager(t *testing.T, fake *hstest.Fake, filePath string) *Manager {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hs, err := hsclient.New(fake.URL(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	return New(hs, st, slog.New(slog.NewTextHandler(io.Discard, nil)), filePath)
}

// fileModeManager builds a Manager against a fake headscale in file mode
// that reads the same policy file the Manager writes.
func fileModeManager(t *testing.T) (*Manager, *hstest.Fake, string) {
	t.Helper()
	fake := hstest.New(testKey)
	t.Cleanup(fake.Close)
	path := filepath.Join(t.TempDir(), "policy.hujson")
	if err := os.WriteFile(path, []byte(`{"acls":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.Mu.Lock()
	fake.PolicyMode, fake.PolicyPath, fake.Policy = ModeFile, path, `{"acls":[]}`
	fake.Mu.Unlock()
	return newManager(t, fake, path), fake, path
}

const samplePolicy = `{"acls":[{"action":"accept","src":["tag:web"],"dst":["tag:db:5432"]}]}`

func mustGet(t *testing.T, m *Manager) *State {
	t.Helper()
	st, err := m.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The mode comes from headscale; nothing is configured or guessed.
func TestModeComesFromHeadscale(t *testing.T) {
	m, _, path := fileModeManager(t)
	st := mustGet(t, m)
	if st.Mode != ModeFile || st.Path != path || !st.FileMounted || !st.FileWritable || !st.Writable || st.ReloadPending {
		t.Fatalf("file mode state = %+v", st)
	}

	fake := hstest.New(testKey)
	defer fake.Close()
	st = mustGet(t, newManager(t, fake, ""))
	if st.Mode != ModeDatabase || !st.Writable || st.FileMounted || st.ReloadPending {
		t.Fatalf("database mode state = %+v", st)
	}
}

// File mode: the file is written and headscale is asked to read it; its
// answer says the policy is in force.
func TestFileModeSaveWritesAndReloads(t *testing.T) {
	m, fake, path := fileModeManager(t)
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != ModeFile || !res.Reloaded || res.ReloadPending || res.Warning != "" {
		t.Fatalf("save = %+v, want reloaded without a warning", res)
	}
	if onDisk, _ := os.ReadFile(path); string(onDisk) != samplePolicy {
		t.Fatalf("policy file = %s", onDisk)
	}
	if bak, _ := os.ReadFile(path + ".bak"); string(bak) != `{"acls":[]}` {
		t.Errorf("backup = %s, want the previous file", bak)
	}
	if fake.Requests["POST /api/headscale/v0/policy/reload"] != 1 {
		t.Errorf("want one reload, got %v", fake.Requests)
	}
	if st := mustGet(t, m); st.Policy != samplePolicy || st.ReloadPending {
		t.Fatalf("state after save = %+v", st)
	}
}

// A policy headscale refuses never reaches the file.
func TestFileModeInvalidPolicyIsNotWritten(t *testing.T) {
	m, _, path := fileModeManager(t)
	_, err := m.Save(context.Background(), `{"acls":[{"src":["INVALID"]}]}`, "")
	if _, ok := hsclient.PolicyInvalid(err); !ok {
		t.Fatalf("want policy_invalid, got %v", err)
	}
	if onDisk, _ := os.ReadFile(path); string(onDisk) != `{"acls":[]}` {
		t.Fatalf("the file must be untouched, is %s", onDisk)
	}
}

// When headscale reads another file than the one mounted here, the save
// says so instead of claiming the policy is in force.
func TestFileModeMountMismatchIsReported(t *testing.T) {
	m, fake, _ := fileModeManager(t)
	other := filepath.Join(t.TempDir(), "other.hujson")
	if err := os.WriteFile(other, []byte(`{"acls":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.Mu.Lock()
	fake.PolicyPath = other
	fake.Mu.Unlock()

	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Reloaded || !res.ReloadPending || !strings.Contains(res.Warning, other) {
		t.Fatalf("save = %+v, want a pending reload that names %s", res, other)
	}
	if !mustGet(t, m).ReloadPending {
		t.Fatal("the mounted file differs from the policy in force: a reload must be pending")
	}
}

// A file changed by hand shows as pending until headscale reads it; Reload
// makes it read the file and reports a file it refuses.
func TestReload(t *testing.T) {
	m, _, path := fileModeManager(t)
	if err := os.WriteFile(path, []byte(samplePolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mustGet(t, m).ReloadPending {
		t.Fatal("a changed file must show as pending")
	}
	st, err := m.Reload(context.Background())
	if err != nil || st.Policy != samplePolicy || st.ReloadPending {
		t.Fatalf("Reload = %+v, %v", st, err)
	}

	if err := os.WriteFile(path, []byte("{\n  \"acls\": [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = m.Reload(context.Background())
	d, ok := hsclient.PolicyInvalid(err)
	if !ok || len(d.PolicyErrors) != 1 {
		t.Fatalf("a broken file: want policy_invalid, got %v", err)
	}
	if st := mustGet(t, m); st.Policy != samplePolicy || !st.ReloadPending {
		t.Fatalf("the last valid policy must stay in force: %+v", st)
	}
}

func TestFileModeWithoutMountIsNotWritable(t *testing.T) {
	fake := hstest.New(testKey)
	defer fake.Close()
	fake.Mu.Lock()
	fake.PolicyMode, fake.PolicyPath = ModeFile, "/etc/headscale/policy.hujson"
	fake.Mu.Unlock()
	m := newManager(t, fake, "")

	if st := mustGet(t, m); st.Writable || st.FileMounted {
		t.Fatalf("state = %+v, want not writable", st)
	}
	_, err := m.Save(context.Background(), samplePolicy, "")
	var nw *NotWritableError
	if !errors.As(err, &nw) || !strings.Contains(nw.Reason, "/etc/headscale/policy.hujson") {
		t.Fatalf("want NotWritableError naming headscale's file, got %v", err)
	}
}

func TestDatabaseModeSave(t *testing.T) {
	fake := hstest.New(testKey)
	defer fake.Close()
	m := newManager(t, fake, "")
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != ModeDatabase || !res.Reloaded || res.ReloadPending || res.UpdatedAt == nil {
		t.Fatalf("database mode: %+v", res)
	}
	if fake.Requests["POST /api/headscale/v0/policy/reload"] != 0 {
		t.Error("database mode needs no reload")
	}
}

// A save with a base hash is refused when the policy changed since, whether
// Head-Control sees the change itself or headscale refuses the write.
func TestSaveIfUnchanged(t *testing.T) {
	fake := hstest.New(testKey)
	defer fake.Close()
	m := newManager(t, fake, "")
	ctx := context.Background()
	base := mustGet(t, m).Hash

	if _, err := m.SaveIfUnchanged(ctx, samplePolicy, "", base); err != nil {
		t.Fatalf("an unchanged policy must save: %v", err)
	}
	_, err := m.SaveIfUnchanged(ctx, `{"acls":[]}`, "", base)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Current.Policy != samplePolicy {
		t.Fatalf("a stale base hash: want a conflict carrying the current policy, got %v", err)
	}
	if _, err := m.SaveIfUnchanged(ctx, `{"acls":[]}`, "", ""); err != nil {
		t.Fatalf("no base hash overwrites: %v", err)
	}
	// The guarded write carries the ETag of the policy it compared.
	if _, err := m.SaveIfUnchanged(ctx, samplePolicy, "", mustGet(t, m).Hash); err != nil {
		t.Fatal(err)
	}
}

// Changes made outside Head-Control show up in the history once seen.
func TestExternalChangeIsSnapshotted(t *testing.T) {
	fake := hstest.New(testKey)
	defer fake.Close()
	m := newManager(t, fake, "")
	mustGet(t, m)
	fake.Mu.Lock()
	fake.Policy = samplePolicy
	fake.Mu.Unlock()
	mustGet(t, m)
	versions, err := m.Versions(10)
	if err != nil || len(versions) != 2 || versions[0].Source != "external-snapshot" {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
}
