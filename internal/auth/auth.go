// Package auth implements Head-Control's single-admin login: constant-time
// password verification (bcrypt hash preferred), server-side revocable
// sessions in SQLite, per-session CSRF tokens, and login rate limiting.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/panagiotis1226/head-control/internal/store"
)

// CookieName variants: the __Host- prefix enforces Secure+Path=/ semantics
// in browsers; a plain name is used when COOKIE_SECURE=false (HTTP LAN use).
const (
	secureCookieName = "__Host-headcontrol_session"
	plainCookieName  = "headcontrol_session"
)

// Manager owns password verification and sessions.
type Manager struct {
	st           *store.Store
	password     string        // plaintext comparison (constant-time), if set
	passwordHash string        // bcrypt, preferred
	lifetime     time.Duration // sliding: extended on use
	maxLifetime  time.Duration // absolute: counted from login, never extended
	secure       bool

	mu        sync.Mutex
	attempts  map[string][]time.Time // reserved login attempts per source, oldest first
	failures  []time.Time            // failed logins from all sources, oldest first
	lastSweep time.Time
	verifySem chan struct{} // bounds concurrent password verification
	now       func() time.Time
	baseDelay time.Duration // failureDelay; shortened in tests
}

// New builds a Manager. lifetime is the sliding session lifetime;
// maxLifetime caps a session's total age regardless of activity.
func New(st *store.Store, password, passwordHash string, lifetime, maxLifetime time.Duration, secureCookies bool) *Manager {
	if maxLifetime < lifetime {
		maxLifetime = lifetime
	}
	return &Manager{
		st:           st,
		password:     password,
		passwordHash: passwordHash,
		lifetime:     lifetime,
		maxLifetime:  maxLifetime,
		secure:       secureCookies,
		attempts:     map[string][]time.Time{},
		verifySem:    make(chan struct{}, maxConcurrentVerify),
		now:          time.Now,
		baseDelay:    failureDelay,
	}
}

const kvCredential = "auth.credential_fingerprint"

// SyncCredential ends every session when the admin password (or hash) is
// not the one those sessions were created under, so rotating the password
// actually locks out whoever held an old session. It reports whether
// sessions were ended. The first run only records the credential.
//
// What is stored never helps recover the password: for ADMIN_PASSWORD_HASH
// a SHA-256 of the hash, for a plaintext ADMIN_PASSWORD a bcrypt hash of it.
func (m *Manager) SyncCredential() (ended bool, err error) {
	stored, err := m.st.GetKV(kvCredential)
	if err != nil {
		return false, err
	}
	if stored != "" && m.credentialMatches(stored) {
		return false, nil
	}
	fp, err := m.credentialFingerprint()
	if err != nil {
		return false, err
	}
	if stored != "" {
		if err := m.st.DeleteAllSessions(); err != nil {
			return false, err
		}
		ended = true
	}
	return ended, m.st.SetKV(kvCredential, fp)
}

const (
	fpHashPrefix  = "hash:"     // + hex(sha256(ADMIN_PASSWORD_HASH))
	fpPlainPrefix = "password:" // + bcrypt(hex(sha256(ADMIN_PASSWORD)))
)

// plainDigest shortens a plaintext password to a fixed length first: bcrypt
// rejects input longer than 72 bytes.
func plainDigest(password string) []byte {
	sum := sha256.Sum256([]byte(password))
	return []byte(hex.EncodeToString(sum[:]))
}

func (m *Manager) credentialFingerprint() (string, error) {
	if m.passwordHash != "" {
		sum := sha256.Sum256([]byte(m.passwordHash))
		return fpHashPrefix + hex.EncodeToString(sum[:]), nil
	}
	h, err := bcrypt.GenerateFromPassword(plainDigest(m.password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return fpPlainPrefix + string(h), nil
}

func (m *Manager) credentialMatches(stored string) bool {
	if m.passwordHash != "" {
		fp, _ := m.credentialFingerprint()
		return subtle.ConstantTimeCompare([]byte(stored), []byte(fp)) == 1
	}
	h, ok := strings.CutPrefix(stored, fpPlainPrefix)
	return ok && bcrypt.CompareHashAndPassword([]byte(h), plainDigest(m.password)) == nil
}

func (m *Manager) cookieName() string {
	if m.secure {
		return secureCookieName
	}
	return plainCookieName
}

// VerifyPassword checks a login attempt in constant time.
func (m *Manager) VerifyPassword(candidate string) bool {
	if m.passwordHash != "" {
		return bcrypt.CompareHashAndPassword([]byte(m.passwordHash), []byte(candidate)) == nil
	}
	return subtle.ConstantTimeCompare([]byte(m.password), []byte(candidate)) == 1
}

// Login rate limiting.
//
// Every login attempt is reserved against its source address BEFORE the
// password is verified, under one lock, so parallel requests cannot all slip
// past the check (the reservation is returned on a successful login). A
// source that used up its attempts is refused until the window moves on.
//
// There is deliberately no global block: a limit shared by everyone lets any
// stranger lock the administrator out. Instead, many recent failures from
// all sources together make every further failure slower, and at most
// maxConcurrentVerify password checks run at once, so a flood cannot pin the
// CPU with bcrypt work.
const (
	perIPLimit          = 5  // attempts per window from one public address
	sharedPeerLimit     = 20 // ... from a loopback/private address (NAT, an unconfigured proxy)
	limitWindow         = time.Minute
	failureDelay        = 300 * time.Millisecond // uniform delay on failure
	maxFailureDelay     = 3 * time.Second
	pressureAfter       = 20 // failures per window before the delay starts growing
	maxConcurrentVerify = 4
	verifyQueueWait     = 10 * time.Second
)

// LoginResult is the outcome of one login attempt.
type LoginResult int

const (
	LoginOK LoginResult = iota
	LoginBadPassword
	LoginRateLimited // this source used up its attempts
	LoginBusy        // too many logins in flight; nothing was verified
)

// rateKey buckets a client address for rate limiting: IPv4 addresses stand
// alone, IPv6 addresses are grouped by /64 (one subscriber controls a whole
// /64, so per-address limits would be meaningless there).
func rateKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}

// limitFor returns how many attempts per window a source gets. Loopback and
// private peers are usually many people behind one address (NAT, or a
// reverse proxy that is not listed in TRUSTED_PROXIES), so they share a
// larger allowance.
func limitFor(ip string) int {
	if addr, err := netip.ParseAddr(ip); err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() {
			return sharedPeerLimit
		}
	}
	return perIPLimit
}

// prune drops timestamps older than the window from a time-ordered slice.
func prune(times []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(times) && !times[i].After(cutoff) {
		i++
	}
	return times[i:]
}

// sweepLocked forgets sources with no recent attempts. It runs at most once
// per window so a single request never pays for scanning the whole map.
func (m *Manager) sweepLocked(now time.Time) {
	if now.Sub(m.lastSweep) < limitWindow {
		return
	}
	m.lastSweep = now
	cutoff := now.Add(-limitWindow)
	for k, times := range m.attempts {
		if kept := prune(times, cutoff); len(kept) == 0 {
			delete(m.attempts, k)
		} else {
			m.attempts[k] = kept
		}
	}
}

// Blocked reports whether ip has used up its attempts. It reserves nothing;
// it only lets the handler turn a blocked source away before reading a body.
func (m *Manager) Blocked(ip string) bool {
	key := rateKey(ip)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.sweepLocked(now)
	m.attempts[key] = prune(m.attempts[key], now.Add(-limitWindow))
	if len(m.attempts[key]) == 0 {
		delete(m.attempts, key)
		return false
	}
	return len(m.attempts[key]) >= limitFor(ip)
}

// reserve atomically claims one attempt for key, or reports the limit hit.
func (m *Manager) reserve(key string, limit int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.sweepLocked(now)
	times := prune(m.attempts[key], now.Add(-limitWindow))
	if len(times) >= limit {
		m.attempts[key] = times
		return false
	}
	m.attempts[key] = append(times, now)
	return true
}

// refund returns the most recent reservation of key (successful login, or an
// attempt that never reached password verification).
func (m *Manager) refund(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if times := m.attempts[key]; len(times) > 1 {
		m.attempts[key] = times[:len(times)-1]
	} else {
		delete(m.attempts, key)
	}
}

// recordFailure notes a failed attempt and returns how long to hold the
// response: the uniform delay, doubling for every pressureAfter failures in
// the window beyond the first batch, capped at maxFailureDelay.
func (m *Manager) recordFailure() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.failures = append(prune(m.failures, now.Add(-limitWindow)), now)
	delay := m.baseDelay
	for n := len(m.failures); n > pressureAfter && delay < maxFailureDelay; n -= pressureAfter {
		delay *= 2
	}
	if delay > maxFailureDelay {
		delay = maxFailureDelay
	}
	return delay
}

// Login runs one complete login attempt from ip: reserve, verify, account.
// On a wrong password it blocks for the failure delay before returning.
func (m *Manager) Login(ctx context.Context, ip, candidate string) LoginResult {
	key := rateKey(ip)
	if !m.reserve(key, limitFor(ip)) {
		return LoginRateLimited
	}
	wait := time.NewTimer(verifyQueueWait)
	defer wait.Stop()
	select {
	case m.verifySem <- struct{}{}:
	case <-ctx.Done():
		m.refund(key)
		return LoginBusy
	case <-wait.C:
		m.refund(key)
		return LoginBusy
	}
	ok := m.VerifyPassword(candidate)
	<-m.verifySem
	if ok {
		m.refund(key)
		return LoginOK
	}
	hold := time.NewTimer(m.recordFailure())
	defer hold.Stop()
	select {
	case <-hold.C:
	case <-ctx.Done():
	}
	return LoginBadPassword
}

// setCookie writes the session cookie (value "" with a past expiry clears it).
func (m *Manager) setCookie(w http.ResponseWriter, basePath, value string, expires time.Time) {
	c := &http.Cookie{
		Name:     m.cookieName(),
		Value:    value,
		Path:     cookiePath(basePath, m.secure),
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
	}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// StartSession mints a session and sets its cookie. Returns the CSRF token.
func (m *Manager) StartSession(w http.ResponseWriter, basePath string) (string, error) {
	token, sess, err := m.st.CreateSession(m.lifetime)
	if err != nil {
		return "", err
	}
	m.setCookie(w, basePath, token, sess.ExpiresAt)
	return sess.CSRFToken, nil
}

// Session resolves the request's session, or nil. When the lookup renewed
// the session, the cookie is re-issued with the new expiry — otherwise the
// browser would drop it at the time set at login while the server still
// considers the session alive.
func (m *Manager) Session(w http.ResponseWriter, r *http.Request, basePath string) *store.Session {
	c, err := r.Cookie(m.cookieName())
	if err != nil || c.Value == "" {
		return nil
	}
	sess, err := m.st.GetSession(c.Value, m.lifetime, m.maxLifetime)
	if err != nil || sess == nil {
		return nil
	}
	if sess.Renewed {
		m.setCookie(w, basePath, c.Value, sess.ExpiresAt)
	}
	return sess
}

// Logout revokes the request's session and clears the cookie.
func (m *Manager) Logout(w http.ResponseWriter, r *http.Request, basePath string) {
	if c, err := r.Cookie(m.cookieName()); err == nil && c.Value != "" {
		m.st.DeleteSession(c.Value)
	}
	m.setCookie(w, basePath, "", time.Unix(0, 0))
}

// LogoutAll revokes every session, on every device, and clears this
// browser's cookie.
func (m *Manager) LogoutAll(w http.ResponseWriter, basePath string) error {
	if err := m.st.DeleteAllSessions(); err != nil {
		return err
	}
	m.setCookie(w, basePath, "", time.Unix(0, 0))
	return nil
}

// cookiePath: __Host- cookies require Path=/; otherwise scope to the base path.
func cookiePath(basePath string, secure bool) string {
	if secure || basePath == "" {
		return "/"
	}
	return basePath
}

// HashPassword generates a bcrypt hash for the hash-password subcommand.
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(h), err
}
