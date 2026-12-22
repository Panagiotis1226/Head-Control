// Package policy orchestrates policy reads and writes across headscale's
// two policy modes. Headscale 0.30 says which mode it runs in.
//
//   - database mode: PUT /policy checks, stores and pushes at once.
//   - file mode: headscale reads the policy from a file and refuses writes
//     through its API. Head-Control checks the policy with a dry run, writes
//     the mounted file atomically (tmp + fsync + rename, keeping a .bak) and
//     asks headscale to read it again (POST /policy/reload), which answers
//     with the policy that is then in force.
//
// Every save (and every change made elsewhere that Head-Control sees) is
// snapshotted into the store for history, diff and rollback.
package policy

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// Policy modes, as headscale reports them.
const (
	ModeDatabase = hsclient.PolicyModeDatabase
	ModeFile     = hsclient.PolicyModeFile
)

// Manager coordinates policy state.
type Manager struct {
	hs       *hsclient.Client
	st       *store.Store
	log      *slog.Logger
	filePath string // headscale's policy file as mounted here; "" = no mount

	saveMu sync.Mutex // serializes read-compare-save cycles of both editors
}

// New builds a Manager. filePath is POLICY_FILE_PATH.
func New(hs *hsclient.Client, st *store.Store, log *slog.Logger, filePath string) *Manager {
	return &Manager{hs: hs, st: st, log: log, filePath: filePath}
}

// State is the policy page's server-side state.
type State struct {
	// Policy is the policy in force. In file mode that is the last valid
	// file headscale read, which may be older than the file on disk.
	Policy    string     `json:"policy"`
	Hash      string     `json:"hash"` // of Policy; echo back as baseHash when saving
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	Mode      string     `json:"mode"` // database|file
	// Path is where headscale reads the policy file from, in file mode.
	Path     string `json:"path,omitempty"`
	Writable bool   `json:"writable"` // can a save succeed at all
	// FileMounted and FileWritable describe POLICY_FILE_PATH in this process.
	FileMounted  bool `json:"fileMounted"`
	FileWritable bool `json:"fileWritable"`
	// ReloadPending is set in file mode when the mounted file differs from
	// the policy in force: headscale has not read it, or refused it.
	ReloadPending bool `json:"reloadPending"`

	// etag guards the write that follows a read; it stays in this process.
	etag string
}

// Get returns the policy in force plus mode and capability state,
// snapshotting changes made elsewhere into history as a side effect.
func (m *Manager) Get(ctx context.Context) (*State, error) {
	p, err := m.hs.GetPolicy(ctx)
	if err != nil {
		return nil, err
	}
	return m.state(p, true), nil
}

func (m *Manager) state(p *hsclient.Policy, snapshot bool) *State {
	if snapshot {
		m.snapshotIfChanged(p.Policy, p.Mode, "external-snapshot", "")
	}
	st := &State{
		Policy:       p.Policy,
		Hash:         store.HashContent(p.Policy),
		UpdatedAt:    p.Updated,
		Mode:         p.Mode,
		Path:         p.Path,
		FileMounted:  m.filePath != "",
		FileWritable: m.fileWritable(),
		etag:         p.ETag,
	}
	if p.Mode == ModeFile {
		st.Writable = st.FileWritable
		if onDisk, err := os.ReadFile(m.filePath); m.filePath != "" && err == nil {
			st.ReloadPending = string(onDisk) != p.Policy
		}
	} else {
		st.Writable = true
	}
	return st
}

// Check runs every check headscale makes of a policy, against its users and
// nodes, and stores nothing. A policy headscale refuses is an
// *hsclient.Error with the code policy_invalid; hsclient.PolicyInvalid reads
// its problems and failed tests.
func (m *Manager) Check(ctx context.Context, policy string) error {
	return m.hs.CheckPolicy(ctx, policy)
}

// SaveResult reports what a save did.
type SaveResult struct {
	Mode      string     `json:"mode"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	// Reloaded says the policy is in force. ReloadPending says the file was
	// written but headscale does not serve it yet; Warning then says why.
	Reloaded      bool   `json:"reloaded"`
	ReloadPending bool   `json:"reloadPending"`
	VersionID     int64  `json:"versionId"`
	Warning       string `json:"warning,omitempty"`
}

// Save applies a policy through whichever mode headscale runs in, whatever
// the policy in force is.
func (m *Manager) Save(ctx context.Context, policyDoc, comment string) (*SaveResult, error) {
	return m.SaveIfUnchanged(ctx, policyDoc, comment, "")
}

// ConflictError reports that the policy is no longer the one the editor
// loaded; Current carries the fresh state.
type ConflictError struct{ Current *State }

func (e *ConflictError) Error() string {
	return "the policy changed since you loaded it (another tab or admin, ACLs Beta, or headscale itself)"
}

// SaveIfUnchanged is Save for editors that loaded the whole document: when
// baseHash is set, the save is refused with a ConflictError unless the
// policy in force still has that hash. An empty baseHash overwrites.
func (m *Manager) SaveIfUnchanged(ctx context.Context, policyDoc, comment, baseHash string) (*SaveResult, error) {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	return m.save(ctx, policyDoc, comment, baseHash)
}

// save does the work of SaveIfUnchanged; the caller holds saveMu.
func (m *Manager) save(ctx context.Context, policyDoc, comment, baseHash string) (*SaveResult, error) {
	cur, err := m.Get(ctx)
	if err != nil {
		return nil, err
	}
	if baseHash != "" && cur.Hash != baseHash {
		return nil, &ConflictError{Current: cur}
	}

	if cur.Mode != ModeFile {
		// Headscale checks, stores and pushes in one call. With a base hash
		// the write carries the ETag of the policy just compared, so a
		// change between that read and this write is refused by headscale
		// itself instead of being overwritten.
		ifMatch := ""
		if baseHash != "" {
			ifMatch = cur.etag
		}
		p, err := m.hs.SetPolicy(ctx, policyDoc, ifMatch)
		if hsclient.IsConflict(err) {
			fresh, gerr := m.Get(ctx)
			if gerr != nil {
				return nil, gerr
			}
			return nil, &ConflictError{Current: fresh}
		}
		if err != nil {
			return nil, err
		}
		id, _ := m.st.SavePolicyVersion(store.PolicyVersion{
			Source: "ui", Mode: ModeDatabase, Content: policyDoc, Comment: comment,
		})
		return &SaveResult{Mode: ModeDatabase, UpdatedAt: p.Updated, Reloaded: true, VersionID: id}, nil
	}

	// File mode. Nothing is written unless headscale accepts the policy.
	if m.filePath == "" {
		return nil, &NotWritableError{Reason: "headscale reads its policy from a file (policy.mode: file, " + cur.Path +
			") and that file is not mounted here. Mount it into this container and set POLICY_FILE_PATH, or switch headscale to policy.mode: database."}
	}
	if err := m.hs.CheckPolicy(ctx, policyDoc); err != nil {
		return nil, err
	}
	if err := m.writeFileAtomic(policyDoc); err != nil {
		return nil, err
	}
	id, _ := m.st.SavePolicyVersion(store.PolicyVersion{
		Source: "ui", Mode: ModeFile, Content: policyDoc, Comment: comment,
	})
	res := &SaveResult{Mode: ModeFile, VersionID: id}

	// Headscale watches the file, but asking for the reload gives an answer
	// now: the policy in force, or why the file was refused.
	p, err := m.hs.ReloadPolicy(ctx)
	switch {
	case err != nil:
		res.ReloadPending = true
		res.Warning = "the policy file was written, but headscale did not reload it: " + reloadFailure(err)
	case p.Policy != policyDoc:
		res.ReloadPending = true
		res.Warning = "the policy file was written, but headscale still serves another policy. It reads " + p.Path +
			"; check that POLICY_FILE_PATH is that same file (mount the directory, not the single file, so a replaced file is seen)."
	default:
		res.Reloaded = true
	}
	return res, nil
}

// Reload asks headscale to read its policy again and returns the state that
// follows. In file mode this is how a file changed by hand takes effect
// with an answer; a file headscale refuses is an *hsclient.Error with the
// code policy_invalid.
func (m *Manager) Reload(ctx context.Context) (*State, error) {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	p, err := m.hs.ReloadPolicy(ctx)
	if err != nil {
		return nil, err
	}
	return m.state(p, true), nil
}

// reloadFailure is the reason of a failed reload, with the first problem
// headscale found when it refused the file.
func reloadFailure(err error) string {
	if d, ok := hsclient.PolicyInvalid(err); ok && len(d.PolicyErrors) > 0 {
		first := d.PolicyErrors[0]
		if first.Line != nil {
			return fmt.Sprintf("line %d: %s", *first.Line, first.Message)
		}
		return first.Message
	}
	if he, ok := hsclient.AsError(err); ok && he.Message() != "" {
		return he.Message()
	}
	return err.Error()
}

// NotWritableError marks saves that cannot proceed in the current setup.
type NotWritableError struct{ Reason string }

func (e *NotWritableError) Error() string { return e.Reason }

// writeFileAtomic writes the policy file via tmp + fsync + rename, keeping
// the previous content in a .bak beside it. Temp files are created in the
// target's directory so the rename stays on one filesystem (the mount).
func (m *Manager) writeFileAtomic(content string) error {
	dir := filepath.Dir(m.filePath)
	if prev, err := os.ReadFile(m.filePath); err == nil {
		if err := os.WriteFile(m.filePath+".bak", prev, 0o644); err != nil {
			m.log.Warn("could not write policy backup", "err", err)
		}
	}
	tmp, err := os.CreateTemp(dir, ".policy-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp policy file (is the mount writable?): %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return fmt.Errorf("writing policy: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("syncing policy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		m.log.Warn("could not chmod policy file", "err", err)
	}
	if err := os.Rename(tmpName, m.filePath); err != nil {
		return fmt.Errorf("replacing policy file: %w", err)
	}
	return nil
}

// Versions lists stored snapshots (without content).
func (m *Manager) Versions(limit int) ([]store.PolicyVersion, error) {
	return m.st.ListPolicyVersions(limit)
}

// Version fetches one snapshot including content.
func (m *Manager) Version(id int64) (*store.PolicyVersion, error) {
	return m.st.GetPolicyVersion(id)
}

func (m *Manager) fileWritable() bool {
	if m.filePath == "" {
		return false
	}
	f, err := os.OpenFile(m.filePath, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// snapshotIfChanged appends a history row when content differs from the
// newest stored snapshot (captures CLI/API/file edits made outside the UI).
func (m *Manager) snapshotIfChanged(content, mode, source, comment string) {
	latest, err := m.st.LatestPolicyHash()
	if err != nil {
		return
	}
	if latest == store.HashContent(content) {
		return
	}
	m.st.SavePolicyVersion(store.PolicyVersion{
		Source: source, Mode: mode, Content: content, Comment: comment,
	})
}
