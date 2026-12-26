package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// Backup of Head-Control's own data, and a readable export of the tailnet.
//
// Neither is a backup of headscale. Machines and keys live in headscale's own
// files; only a copy of those brings a tailnet back as it was. That is what
// deploy/backup/head-control-backup.sh on the host is for.

// maxRestoreUpload bounds an uploaded backup. The database holds text only
// (an audit log, at most 200 policy versions), so this is far above real use.
const maxRestoreUpload = 512 << 20

// backupTempDir makes a private directory for one backup or restore, inside
// the data directory so the copy never crosses onto another disk.
func (s *Server) backupTempDir() (string, error) {
	base := s.cfg.DataDir
	if base == "" {
		base = os.TempDir()
	}
	return os.MkdirTemp(base, ".backup-*") // mode 0700
}

// handleBackupDatabase downloads a copy of Head-Control's database: history,
// audit log, labels and rule names — without sessions or the credential
// fingerprint.
func (s *Server) handleBackupDatabase(w http.ResponseWriter, r *http.Request) {
	dir, err := s.backupTempDir()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "cannot prepare the backup: "+err.Error())
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "head-control.db")
	if err := s.st.BackupTo(path, Version); err != nil {
		s.audit(store.AuditEntry{Action: "backup.download", Outcome: "error", Error: err.Error()})
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.audit(store.AuditEntry{Action: "backup.download", Summary: fmt.Sprintf("Head-Control database, %d bytes", fi.Size())})

	name := "head-control-backup-" + time.Now().UTC().Format("20060102-150405") + ".db"
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(fi.Size()))
	// A large file on a slow line may need longer than the server's usual limit.
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
}

// handleBackupRestore takes an uploaded backup (the request body is the
// file) and replaces Head-Control's history and labels with it. With
// ?dryRun=true it only says what the file holds.
func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	dryRun := r.URL.Query().Get("dryRun") == "true"
	dir, err := s.backupTempDir()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "cannot prepare the restore: "+err.Error())
		return
	}
	defer os.RemoveAll(dir)

	http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Minute))
	path := filepath.Join(dir, "upload.db")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxRestoreUpload))
	f.Close()
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "the file is larger than a Head-Control backup can be")
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", "the upload was cut off: "+err.Error())
		return
	}
	if n == 0 {
		writeErr(w, http.StatusBadRequest, "not_a_backup", "no file was sent")
		return
	}

	notABackup := func(err error) {
		writeErr(w, http.StatusBadRequest, "not_a_backup",
			"this file is not a Head-Control backup ("+strings.TrimPrefix(err.Error(), store.ErrNotABackup.Error()+": ")+")")
	}
	if dryRun {
		info, err := store.InspectBackup(path)
		if err != nil {
			notABackup(err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"backup": info})
		return
	}

	info, err := s.st.RestoreFrom(path)
	if err != nil {
		if errors.Is(err, store.ErrNotABackup) {
			notABackup(err)
			return
		}
		s.audit(store.AuditEntry{Action: "backup.restore", Outcome: "error", Error: err.Error()})
		writeErr(w, http.StatusInternalServerError, "internal", "the restore failed and nothing was changed: "+err.Error())
		return
	}
	// Written after the restore, so it is the newest entry of the restored log.
	summary := fmt.Sprintf("%d audit entries, %d policy versions", info.Rows["audit_log"], info.Rows["policy_versions"])
	if info.CreatedAt != "" {
		summary = "backup of " + info.CreatedAt + ": " + summary
	}
	s.audit(store.AuditEntry{Action: "backup.restore", Summary: summary})
	writeJSON(w, http.StatusOK, map[string]any{"restored": info})
}

// handleBackupExport downloads a ZIP of readable files: what headscale's API
// says about the tailnet, and Head-Control's own records. It is a record to
// read, compare or keep; it cannot be restored.
func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var problems []string

	add := func(name string, content []byte) {
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		if err == nil {
			_, err = fw.Write(content)
		}
		if err != nil {
			problems = append(problems, name+": "+err.Error())
		}
	}
	addJSON := func(name string, v any) {
		out, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			return
		}
		add(name, append(out, '\n'))
	}
	// One part that cannot be read does not stop the others.
	part := func(name string, err error) bool {
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			return false
		}
		return true
	}
	ctx := r.Context()

	hsVersion, _ := s.hs.ServerVersion(ctx)
	addJSON("head-control.json", map[string]any{
		"exportedAt":        now.Format(time.RFC3339),
		"headControl":       Version,
		"headscaleUrl":      s.cfg.HeadscaleURL,
		"headscaleVersion":  hsVersion,
		"basePath":          s.cfg.BasePath,
		"policyFileMounted": s.cfg.PolicyFilePath != "",
	})

	if users, err := s.hs.ListUsers(ctx, hsclient.UserFilter{}); part("headscale/users.json", err) {
		addJSON("headscale/users.json", users)
	}
	if nodes, err := s.hs.ListNodes(ctx, hsclient.NodeFilter{}); part("headscale/machines.json", err) {
		addJSON("headscale/machines.json", nodes)
	}
	if keys, err := s.hs.ListAuthKeys(ctx, hsclient.AuthKeyFilter{}); part("headscale/auth-keys.json", err) {
		for i := range keys {
			keys[i].Key = maskSecret(keys[i].Key)
		}
		addJSON("headscale/auth-keys.json", keys)
	}
	if keys, err := s.hs.ListAPIKeys(ctx, ""); part("headscale/api-keys.json", err) {
		addJSON("headscale/api-keys.json", keys)
	}
	if clients, err := s.hs.ListOAuthClients(ctx); part("headscale/oauth-clients.json", err) {
		addJSON("headscale/oauth-clients.json", clients)
	}
	if tags, err := s.hs.ListTags(ctx, ""); part("headscale/tags.json", err) {
		addJSON("headscale/tags.json", tags)
	}
	// The running configuration as headscale reports it: secrets are
	// redacted by headscale itself.
	if cfg, err := s.hs.Config(ctx, false); part("headscale/config.yaml", err) {
		add("headscale/config.yaml", []byte(cfg))
	}
	if state, err := s.policy.Get(ctx); part("headscale/policy.hujson", err) {
		add("headscale/policy.hujson", []byte(state.Policy))
	}
	if s.dns.Enabled() {
		if state, err := s.dns.Load(); part("headscale/dns-records.json", err) {
			addJSON("headscale/dns-records.json", state.Records)
		}
	}

	if entries, err := s.st.ListAudit(store.AuditFilter{All: true}); part("head-control/audit-log.json", err) {
		addJSON("head-control/audit-log.json", entries)
	}
	if labels, err := s.st.KeyLabels(); part("head-control/key-labels.json", err) {
		addJSON("head-control/key-labels.json", labels)
	}
	if meta, err := s.st.ListRuleMeta(); part("head-control/rule-names.json", err) {
		addJSON("head-control/rule-names.json", meta)
	}
	if handoffs, err := s.st.ListHandoffs(500); part("head-control/registrations.json", err) {
		addJSON("head-control/registrations.json", handoffs)
	}
	if versions, err := s.st.ListPolicyVersions(keepPolicyVersions); part("head-control/policy-history", err) {
		for _, v := range versions {
			full, err := s.st.GetPolicyVersion(v.ID)
			if err != nil || full == nil {
				continue
			}
			name := fmt.Sprintf("head-control/policy-history/%06d-%s-%s.hujson", v.ID, v.SavedAt.UTC().Format("20060102-150405"), safeName(v.Source))
			add(name, []byte(full.Content))
		}
	}

	sort.Strings(problems)
	readme := exportReadme
	if len(problems) > 0 {
		readme += "\nNot everything could be read. Missing from this export:\n  " + strings.Join(problems, "\n  ") + "\n"
	}
	add("README.txt", []byte(readme))
	if err := zw.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.audit(store.AuditEntry{Action: "backup.export", Summary: fmt.Sprintf("readable export, %d bytes", buf.Len())})

	name := "head-control-export-" + now.Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(buf.Len()))
	w.WriteHeader(http.StatusOK)
	w.Write(buf.Bytes())
}

const exportReadme = `Head-Control export

These files are a readable record of a tailnet at one moment:

  headscale/      what headscale's API reports: users, machines, the policy,
                  auth keys, API keys and OAuth clients (their names and
                  dates, never the secrets), tags, DNS records, and the
                  configuration headscale runs with (its secrets redacted)
  head-control/   Head-Control's own records: audit log, policy history,
                  key labels, rule names, registration history

This is not a backup. It cannot be restored: headscale does not hand out the
secrets of its keys, and a machine's registration depends on headscale's own
private key. Use it to look something up, to compare two points in time, or
to rebuild by hand.

For a backup that brings everything back, machines and keys included, use
deploy/backup/head-control-backup.sh on the server (docs/backup.md).
`

// maskSecret keeps the start of a key so it can be recognised, never the key.
// Headscale lists auth keys already shortened; this makes sure of it.
func maskSecret(key string) string {
	if len(key) <= 24 || strings.HasSuffix(key, "***") {
		return key
	}
	return key[:20] + "…"
}

// safeName keeps a value usable as part of a file name.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}
