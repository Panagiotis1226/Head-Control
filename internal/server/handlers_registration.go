package server

import (
	"fmt"
	"net/http"
	"regexp"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// authIDRe extracts an auth ID from a raw ID or a pasted registration URL.
// Headscale's auth IDs start with "hskey-authreq-"; other variants are
// matched permissively.
var authIDRe = regexp.MustCompile(`hskey-[A-Za-z]+-[0-9A-Za-z-]+`)

func extractAuthID(input string) string {
	if m := authIDRe.FindString(input); m != "" {
		return m
	}
	return input
}

// handleAuthLookup says what a machine waits for under an auth ID: a
// registration or an SSH check, and from which machine. The ID is a secret,
// so it travels in the body, and a lookup leaves no trace in the history.
func (s *Server) handleAuthLookup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AuthID string `json:"authId"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	authID := extractAuthID(req.AuthID)
	if authID == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "authId is required")
		return
	}
	ar, err := s.hs.GetAuthRequest(r.Context(), authID)
	if err != nil {
		writeAuthErr(w, err, authID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request": ar})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID string `json:"userId"`
		AuthID string `json:"authId"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	authID := extractAuthID(req.AuthID)
	if req.UserID == "" || authID == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "userId and authId are required")
		return
	}
	// The history names the user; the ID alone says little later on.
	userName := req.UserID
	if u, err := s.hs.GetUser(r.Context(), req.UserID); err == nil {
		userName = u.Name
	}

	node, err := s.hs.RegisterAuthRequest(r.Context(), authID, req.UserID)
	cli := fmt.Sprintf("headscale auth register %s %s", shq(shortAuthID(authID)), shq(userName))

	// An error text never keeps the whole ID: a failed attempt can leave it
	// valid, and the history is exported.
	status, detail := "ok", ""
	if err != nil {
		status, detail = "failed", scrubAuthID(err.Error(), authID)
	}
	s.st.AppendHandoff(store.Handoff{AuthID: shortAuthID(authID), Kind: "register", UserName: userName, Status: status, Detail: detail})
	if err != nil {
		s.audit(store.AuditEntry{Action: "auth.register", TargetName: userName, Summary: "authId " + shortAuthID(authID), Outcome: "error", Error: detail, CLI: cli})
		writeAuthErr(w, err, authID)
		return
	}
	s.audit(store.AuditEntry{Action: "auth.register", TargetType: "node", TargetID: node.ID, TargetName: userName,
		Summary: fmt.Sprintf("authId %s, node %s", shortAuthID(authID), node.Name), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

// handleAuthApprove lets an SSH check pass. A registration cannot be
// approved: it needs a user (handleRegister).
func (s *Server) handleAuthApprove(w http.ResponseWriter, r *http.Request) {
	s.handleAuthDecision(w, r, "approve")
}

// handleAuthReject refuses a registration or an SSH check.
func (s *Server) handleAuthReject(w http.ResponseWriter, r *http.Request) {
	s.handleAuthDecision(w, r, "reject")
}

func (s *Server) handleAuthDecision(w http.ResponseWriter, r *http.Request, kind string) {
	var req struct {
		AuthID string `json:"authId"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	authID := extractAuthID(req.AuthID)
	if authID == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "authId is required")
		return
	}
	var err error
	if kind == "approve" {
		err = s.hs.ApproveAuthRequest(r.Context(), authID)
	} else {
		err = s.hs.RejectAuthRequest(r.Context(), authID)
	}
	cli := fmt.Sprintf("headscale auth %s %s", kind, shq(shortAuthID(authID)))

	status, detail := "ok", ""
	if err != nil {
		status, detail = "failed", scrubAuthID(err.Error(), authID)
	}
	s.st.AppendHandoff(store.Handoff{AuthID: shortAuthID(authID), Kind: kind, Status: status, Detail: detail})
	if err != nil {
		s.audit(store.AuditEntry{Action: "auth." + kind, Summary: "authId " + shortAuthID(authID), Outcome: "error", Error: detail, CLI: cli})
		if hsclient.IsCode(err, hsclient.CodeAuthRequestKind) && kind == "approve" {
			writeErr(w, http.StatusConflict, hsclient.CodeAuthRequestKind,
				"this is a registration, not an SSH check — register it to a user instead of approving it")
			return
		}
		writeAuthErr(w, err, authID)
		return
	}
	s.audit(store.AuditEntry{Action: "auth." + kind, Summary: "authId " + shortAuthID(authID), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListHandoffs(w http.ResponseWriter, r *http.Request) {
	handoffs, err := s.st.ListHandoffs(100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if handoffs == nil {
		handoffs = []store.Handoff{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"handoffs": handoffs})
}
