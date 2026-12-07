package policy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/hsclient/hstest"
	"github.com/panagiotis1226/head-control/internal/store"
)

type fakeReloader struct {
	err   error
	calls int
}

func (r *fakeReloader) SignalHUP(context.Context) error {
	r.calls++
	return r.err
}

// fileModeManager builds a Manager against a fake headscale in file mode
// with a writable policy file.
func fileModeManager(t *testing.T, reloader Reloader) (*Manager, *hstest.Fake, string) {
	t.Helper()
	fake := hstest.New("hskey-api-uipfx-secret")
	t.Cleanup(fake.Close)
	fake.Mu.Lock()
	fake.PolicyMode = "file"
	fake.Policy = `{"acls":[]}`
	fake.Mu.Unlock()

	path := filepath.Join(t.TempDir(), "policy.hujson")
	if err := os.WriteFile(path, []byte(`{"acls":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hs, err := hsclient.New(fake.URL(), "hskey-api-uipfx-secret")
	if err != nil {
		t.Fatal(err)
	}
	return New(hs, st, slog.New(slog.NewTextHandler(io.Discard, nil)), "file", path, reloader), fake, path
}

const samplePolicy = `{"acls":[{"action":"accept","src":["tag:web"],"dst":["tag:db:5432"]}]}`

func statePending(t *testing.T, m *Manager) bool {
	t.Helper()
	st, err := m.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st.ReloadPending
}

func TestFileModeSignalDeliveredClearsPending(t *testing.T) {
	r := &fakeReloader{}
	m, _, path := fileModeManager(t, r)
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reloaded || res.ReloadPending || res.Warning != "" || r.calls != 1 {
		t.Fatalf("got %+v after %d signals, want reloaded with one signal", res, r.calls)
	}
	if onDisk, _ := os.ReadFile(path); string(onDisk) != samplePolicy {
		t.Fatalf("policy file = %s", onDisk)
	}
	if statePending(t, m) {
		t.Fatal("no reload should be pending after a delivered signal")
	}
}

func TestFileModeFailedSignalStaysPendingUntilNextSuccess(t *testing.T) {
	r := &fakeReloader{err: errors.New("docker socket unreachable")}
	m, _, _ := fileModeManager(t, r)
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Reloaded || !res.ReloadPending || res.Warning == "" {
		t.Fatalf("got %+v, want a pending reload with a warning", res)
	}
	if !statePending(t, m) {
		t.Fatal("the reload must stay pending after a failed signal")
	}

	r.err = nil
	if res, err = m.Save(context.Background(), samplePolicy, ""); err != nil || !res.Reloaded {
		t.Fatalf("second save: %+v, %v", res, err)
	}
	if statePending(t, m) {
		t.Fatal("a later delivered signal must clear the pending reload")
	}
}

func TestFileModeWithoutIntegrationPendingUntilConfirmed(t *testing.T) {
	m, _, _ := fileModeManager(t, nil)
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Reloaded || !res.ReloadPending {
		t.Fatalf("got %+v, want a pending reload", res)
	}
	if !statePending(t, m) {
		t.Fatal("the reload must stay pending")
	}
	if err := m.ConfirmReload(); err != nil {
		t.Fatal(err)
	}
	if statePending(t, m) {
		t.Fatal("confirming must clear the pending reload")
	}
}

func TestDatabaseModeNeverPending(t *testing.T) {
	fake := hstest.New("hskey-api-uipfx-secret")
	defer fake.Close()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hs, _ := hsclient.New(fake.URL(), "hskey-api-uipfx-secret")
	m := New(hs, st, slog.New(slog.NewTextHandler(io.Discard, nil)), "auto", "", nil)
	res, err := m.Save(context.Background(), samplePolicy, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "database" || !res.Reloaded || res.ReloadPending || statePending(t, m) {
		t.Fatalf("database mode: %+v", res)
	}
}
