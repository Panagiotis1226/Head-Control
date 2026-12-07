package server

import (
	"net/http"
	"time"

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
		s.auditLoginBlocked(ip)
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
		s.auditLoginBlocked(ip)
		writeErr(w, http.StatusTooManyRequests, "rate_limited", tooMany)
		return
	case auth.LoginBusy:
		writeErr(w, http.StatusServiceUnavailable, "busy", "too many logins in progress — try again in a moment")
		return
	case auth.LoginBadPassword:
		s.log.Info("failed login attempt", "ip", ip)
		// Bounded by the limiter: a source gets a handful of verified
		// attempts per minute, so it cannot flood the audit log this way.
		s.audit(store.AuditEntry{Action: "auth.login_failed", Summary: "from " + ip, Outcome: "error", Error: "incorrect password"})
		writeErr(w, http.StatusUnauthorized, "bad_credentials", "incorrect password")
		return
	}
	csrf, err := s.auth.StartSession(w, s.cfg.BasePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	s.audit(store.AuditEntry{Action: "auth.login", Summary: "from " + ip})
	writeJSON(w, http.StatusOK, map[string]any{"csrfToken": csrf})
}

// blockedAuditEvery limits "source blocked" audit entries to one per source
// per window: refused requests are unlimited in number, audit rows must not be.
const blockedAuditEvery = time.Minute

// auditLoginBlocked records that a source ran into the login limit.
func (s *Server) auditLoginBlocked(ip string) {
	now := time.Now()
	s.blockedMu.Lock()
	last, seen := s.blockedAudit[ip]
	fresh := !seen || now.Sub(last) >= blockedAuditEvery
	if fresh {
		for k, t := range s.blockedAudit { // forget sources that went quiet
			if now.Sub(t) >= blockedAuditEvery {
				delete(s.blockedAudit, k)
			}
		}
		s.blockedAudit[ip] = now
	}
	s.blockedMu.Unlock()
	if !fresh {
		return
	}
	s.log.Info("login attempts blocked", "ip", ip)
	s.audit(store.AuditEntry{Action: "auth.login_blocked", Summary: "from " + ip + " — further attempts are refused for up to a minute",
		Outcome: "error", Error: "too many login attempts"})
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
