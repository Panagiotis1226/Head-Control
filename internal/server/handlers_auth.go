package server

import (
	"net/http"

	"github.com/panagiotis1226/head-control/internal/auth"
	"github.com/panagiotis1226/head-control/internal/store"
)

// maxLoginBody caps the login request body: a password, not a document.
const maxLoginBody = 4 << 10

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	const tooMany = "too many login attempts — wait a minute and try again"
	ip := s.clientIP(r)
	// Cheap early exit; the authoritative, atomic check is inside auth.Login.
	if s.auth.Blocked(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", tooMany)
		return
	}
	// The body is read BEFORE the attempt is reserved, so a client cannot
	// pass the limiter first and deliver its guess later.
	var req struct {
		Password string `json:"password"`
	}
	if !decodeBodyLimit(w, r, &req, maxLoginBody) {
		return
	}
	switch s.auth.Login(r.Context(), ip, req.Password) {
	case auth.LoginRateLimited:
		writeErr(w, http.StatusTooManyRequests, "rate_limited", tooMany)
		return
	case auth.LoginBusy:
		writeErr(w, http.StatusServiceUnavailable, "busy", "too many logins in progress — try again in a moment")
		return
	case auth.LoginBadPassword:
		s.log.Info("failed login attempt", "ip", ip)
		writeErr(w, http.StatusUnauthorized, "bad_credentials", "incorrect password")
		return
	}
	csrf, err := s.auth.StartSession(w, s.cfg.BasePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"csrfToken": csrf})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(w, r, s.cfg.BasePath)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleLogoutAll ends every session on every device ("Log out everywhere").
func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.LogoutAll(w, s.cfg.BasePath); err != nil {
		s.audit(store.AuditEntry{Action: "auth.logout_all", Outcome: "error", Error: err.Error()})
		writeErr(w, http.StatusInternalServerError, "internal", "could not end the sessions")
		return
	}
	s.audit(store.AuditEntry{Action: "auth.logout_all", Summary: "all sessions ended"})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSession lets the SPA discover login state + its CSRF token.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess := s.auth.Session(w, r, s.cfg.BasePath)
	if sess == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrfToken":     sess.CSRFToken,
	})
}
