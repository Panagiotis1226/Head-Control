package server

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/panagiotis1226/head-control/internal/store"
)

type ctxKey int

const sessionKey ctxKey = iota

// securityHeaders sets a strict CSP and friends on every response.
// style-src 'unsafe-inline' is required by CodeMirror's injected styles;
// img-src https: allows OIDC profile picture URLs.
//
// hsts adds Strict-Transport-Security. It follows COOKIE_SECURE: that
// setting already means "this instance is reached over HTTPS", and browsers
// ignore the header on plain HTTP anyway, so HTTP-only installs are unaffected.
func securityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy",
				"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
					"img-src 'self' data: https:; connect-src 'self'; font-src 'self'; "+
					"frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// noStore keeps API answers out of every cache, the browser's included: they
// hold the tailnet's state, the policy and, once, a new key's secret.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// requireAuth gates the API behind a valid session and stashes it in context.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.auth.Session(w, r, s.cfg.BasePath)
		if sess == nil {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "not logged in")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	})
}

// requireCSRF enforces the per-session CSRF token on mutating methods.
func (s *Server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		sess, _ := r.Context().Value(sessionKey).(*store.Session)
		token := r.Header.Get("X-CSRF-Token")
		if sess == nil || token == "" ||
			subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRFToken)) != 1 {
			writeErr(w, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP returns the address a login attempt is rate-limited and logged
// under. X-Forwarded-For is a header any client can send, so it is believed
// only when the connection itself comes from an address listed in
// TRUSTED_PROXIES. The header is then read right to left, skipping further
// trusted proxies: the first address that is not one of ours is the client.
// Everything to its left was supplied by that client and is ignored.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	forwarded := r.Header.Values("X-Forwarded-For")
	if !s.trustedProxy(peer) {
		if len(forwarded) > 0 && len(s.cfg.TrustedProxies) == 0 && (peer.IsLoopback() || peer.IsPrivate()) {
			addr := peer.String()
			s.proxyHint.Store(&addr)
			s.warnProxy.Do(func() {
				s.log.Warn("a login request carried X-Forwarded-For but TRUSTED_PROXIES is not set, so the header was ignored "+
					"and everyone behind this address shares one login rate limit; if it is your reverse proxy, set TRUSTED_PROXIES",
					"peer", peer.String())
			})
		}
		return peer.String()
	}
	hops := strings.Split(strings.Join(forwarded, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break // malformed entry: nothing to its left can be trusted either
		}
		hop = hop.Unmap()
		if !s.trustedProxy(hop) {
			return hop.String()
		}
	}
	return peer.String()
}

// trustedProxy reports whether addr is one of the operator's reverse proxies.
func (s *Server) trustedProxy(addr netip.Addr) bool {
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
