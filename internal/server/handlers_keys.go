package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// ---- auth keys (headscale 0.29 called them pre-auth keys) ----

func (s *Server) handleListAuthKeys(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	keys, err := s.hs.ListAuthKeys(r.Context(), hsclient.AuthKeyFilter{UserID: q.Get("user"), Tag: q.Get("tag")})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	// Labels are Head-Control's own notes on a key. Keys made with headscale
	// 0.30 carry a description in headscale itself; labels remain for keys
	// made before, and because a description cannot be changed later.
	labels, _ := s.st.KeyLabels()
	writeJSON(w, http.StatusOK, map[string]any{"authKeys": keys, "labels": labels, "onHeadscale030Since": s.firstSeen030()})
}

// kvFirstSeen030 holds when this installation first reached a headscale
// with API v0, as RFC 3339.
const kvFirstSeen030 = "headscale_030_first_seen"

// firstSeen030 returns when this Head-Control first reached headscale 0.30,
// and records "now" the first time it is asked after a successful call.
//
// Keys made by an older headscale work in 0.30 and 0.31 but stop in 0.32
// unless they were used once in between. Headscale does not say which keys
// those are. A key made before this time and not used since might be one;
// a key made or used after it is not. The time is at or after the real
// upgrade, so the hint can name a key that is fine but never misses one.
func (s *Server) firstSeen030() *time.Time {
	raw, err := s.st.GetKV(kvFirstSeen030)
	if err != nil {
		return nil
	}
	if raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return &t
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.st.SetKV(kvFirstSeen030, now.Format(time.RFC3339)); err != nil {
		return nil
	}
	return &now
}

// maxKeyDescription is headscale's limit for an auth key's description.
const maxKeyDescription = 50

func (s *Server) handleCreateAuthKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		// Exactly one of UserID and Tags: a key is one user's, or for tags.
		UserID      string     `json:"userId,omitempty"`
		Tags        []string   `json:"tags,omitempty"`
		Description string     `json:"description,omitempty"`
		Reusable    bool       `json:"reusable"`
		Ephemeral   bool       `json:"ephemeral"`
		Preapproved bool       `json:"preapproved"`
		Expiry      *time.Time `json:"expiry,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if (req.UserID == "") == (len(req.Tags) == 0) {
		writeErr(w, http.StatusBadRequest, "bad_request", "a key is for one user or for tags: send userId or tags, not both")
		return
	}
	if len([]rune(req.Description)) > maxKeyDescription {
		writeErr(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("the description can be at most %d characters", maxKeyDescription))
		return
	}
	// Headscale requires an expiry. One hour is its own default.
	expiry := time.Now().Add(time.Hour)
	if req.Expiry != nil {
		if req.Expiry.Before(time.Now()) {
			writeErr(w, http.StatusBadRequest, "bad_request", "expiry must be in the future")
			return
		}
		expiry = *req.Expiry
	}
	key, err := s.hs.CreateAuthKey(r.Context(), hsclient.CreateAuthKeyRequest{
		UserID: req.UserID, Tags: req.Tags, Description: req.Description,
		Reusable: req.Reusable, Ephemeral: req.Ephemeral, Preapproved: req.Preapproved, Expiry: expiry,
	})
	owner := req.UserID
	if owner == "" {
		owner = strings.Join(req.Tags, ",")
	}
	cli := fmt.Sprintf("headscale auth keys create %s --expiry %s", shq(owner), expiry.UTC().Format(time.RFC3339))
	if req.Reusable {
		cli += " --reusable"
	}
	if req.Ephemeral {
		cli += " --ephemeral"
	}
	if req.Preapproved {
		cli += " --preapproved"
	}
	if req.Description != "" {
		cli += " --description " + shq(req.Description)
	}
	if err != nil {
		s.audit(store.AuditEntry{Action: "authkey.create", Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	// The audit entry records metadata only — never the key secret.
	s.audit(store.AuditEntry{
		Action: "authkey.create", TargetType: "authkey", TargetID: key.ID, TargetName: req.Description,
		Summary: fmt.Sprintf("owner %s, reusable=%t, ephemeral=%t, preapproved=%t", owner, req.Reusable, req.Ephemeral, req.Preapproved),
		CLI:     cli,
	})
	// The full secret is in key.Key — shown once by the UI, never stored.
	writeJSON(w, http.StatusOK, map[string]any{"authKey": key})
}

// handleRevokeAuthKey stops a key from working at once. Headscale keeps
// the record, marked revoked, until it removes it; nodes that joined with
// the key stay.
func (s *Server) handleRevokeAuthKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.hs.RevokeAuthKey(r.Context(), id)
	cli := fmt.Sprintf("headscale auth keys delete %s", shq(id))
	if err != nil {
		s.audit(store.AuditEntry{Action: "authkey.revoke", TargetType: "authkey", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "authkey.revoke", TargetType: "authkey", TargetID: id, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetKeyLabel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Label string `json:"label"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.st.SetKeyLabel(id, req.Label); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- API keys ----

// ownKeyID returns the ID of the API key Head-Control itself uses, as
// headscale reports it ("" if headscale cannot be asked right now).
func (s *Server) ownKeyID(r *http.Request) string {
	if id := s.health.get().KeyID; id != "" {
		return id
	}
	if me, err := s.hs.Me(r.Context()); err == nil && me.Credential != nil {
		return me.Credential.ID
	}
	return ""
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.hs.ListAPIKeys(r.Context(), "")
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"apiKeys":             keys,
		"uiApiKeyId":          s.ownKeyID(r),
		"uiApiKeyPrefix":      s.hs.APIKeyPrefix(),
		"onHeadscale030Since": s.firstSeen030(),
	})
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Expiry *time.Time `json:"expiry,omitempty"`
		// UserID records a user as the key's owner. The owner does not limit
		// the key; headscale deletes the key with that user.
		UserID string `json:"userId,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	// Headscale requires an expiry. 90 days is its own default.
	exp := time.Now().Add(90 * 24 * time.Hour)
	if req.Expiry != nil {
		if req.Expiry.Before(time.Now()) {
			writeErr(w, http.StatusBadRequest, "bad_request", "expiry must be in the future")
			return
		}
		exp = *req.Expiry
	}
	cli := "headscale api keys create --expiry " + exp.UTC().Format(time.RFC3339)
	summary := "expires " + exp.UTC().Format(time.RFC3339)
	if req.UserID != "" {
		// The history names the owner; the ID alone says little later on.
		owner := req.UserID
		if u, err := s.hs.GetUser(r.Context(), req.UserID); err == nil {
			owner = u.Name
		}
		cli += " --user " + shq(owner)
		summary += ", owner " + owner
	}
	key, err := s.hs.CreateAPIKey(r.Context(), exp, req.UserID)
	if err != nil {
		s.audit(store.AuditEntry{Action: "apikey.create", Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "apikey.create", TargetType: "apikey", TargetID: key.ID, TargetName: key.Prefix,
		Summary: summary, CLI: cli})
	// The secret (key.Key) is shown once by the UI; never persisted here.
	writeJSON(w, http.StatusOK, map[string]any{"apiKey": key})
}

// handleRevokeAPIKey makes headscale refuse a key from its next request
// on. Revoking the key Head-Control itself uses would cut this UI off, so
// that needs an explicit confirmation.
func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	confirmed := r.URL.Query().Get("confirmSelfLockout") == "true"
	if !confirmed {
		own := s.ownKeyID(r)
		if own == "" {
			// Without knowing which key is ours, a revoke could be the one
			// that locks the UI out. Refuse rather than guess.
			writeErr(w, http.StatusBadGateway, "upstream_error",
				"could not ask headscale which API key Head-Control uses, so this key was not revoked. Try again.")
			return
		}
		if id == own {
			writeErr(w, http.StatusConflict, "self_lockout",
				"this is the API key Head-Control itself uses — revoking it will break this UI until HEADSCALE_API_KEY is updated. Pass confirmSelfLockout=true to proceed.")
			return
		}
	}
	prefix := ""
	if k, err := s.hs.GetAPIKey(r.Context(), id); err == nil {
		prefix = k.Prefix
	}
	err := s.hs.RevokeAPIKey(r.Context(), id)
	cli := "headscale api keys delete " + shq(id)
	if err != nil {
		s.audit(store.AuditEntry{Action: "apikey.revoke", TargetType: "apikey", TargetID: id, TargetName: prefix, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "apikey.revoke", TargetType: "apikey", TargetID: id, TargetName: prefix, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- OAuth clients ----

func (s *Server) handleListOAuthClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.hs.ListOAuthClients(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"oauthClients": clients, "scopes": hsclient.Scopes})
}

func (s *Server) handleCreateOAuthClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Description string   `json:"description,omitempty"`
		Scopes      []string `json:"scopes"`
		Tags        []string `json:"tags,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Scopes) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "a client needs at least one scope")
		return
	}
	if len([]rune(req.Description)) > maxKeyDescription {
		writeErr(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("the description can be at most %d characters", maxKeyDescription))
		return
	}
	client, err := s.hs.CreateOAuthClient(r.Context(), hsclient.CreateOAuthClientRequest{
		Description: req.Description, Scopes: req.Scopes, Tags: req.Tags,
	})
	cli := "headscale api oauth-clients create " + shq(strings.Join(req.Scopes, ","))
	if len(req.Tags) > 0 {
		cli += " --tags " + shq(strings.Join(req.Tags, ","))
	}
	if req.Description != "" {
		cli += " -d " + shq(req.Description)
	}
	if err != nil {
		s.audit(store.AuditEntry{Action: "oauthclient.create", TargetType: "oauthclient", TargetName: req.Description, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	summary := "scopes " + strings.Join(req.Scopes, ", ")
	if len(req.Tags) > 0 {
		summary += "; tags " + strings.Join(req.Tags, ", ")
	}
	// The audit entry records metadata only — never the client secret.
	s.audit(store.AuditEntry{
		Action: "oauthclient.create", TargetType: "oauthclient", TargetID: client.ID, TargetName: req.Description,
		Summary: summary, CLI: cli,
	})
	// The secret is in client.Key — shown once by the UI, never stored.
	writeJSON(w, http.StatusOK, map[string]any{"oauthClient": client})
}

// handleRevokeOAuthClient stops a client and every token it minted at
// once. Keys and nodes made with it stay.
func (s *Server) handleRevokeOAuthClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	name := ""
	if c, err := s.hs.GetOAuthClient(r.Context(), id); err == nil {
		name = c.Description
	}
	err := s.hs.RevokeOAuthClient(r.Context(), id)
	cli := "headscale api oauth-clients delete " + shq(id)
	if err != nil {
		s.audit(store.AuditEntry{Action: "oauthclient.revoke", TargetType: "oauthclient", TargetID: id, TargetName: name, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "oauthclient.revoke", TargetType: "oauthclient", TargetID: id, TargetName: name, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
