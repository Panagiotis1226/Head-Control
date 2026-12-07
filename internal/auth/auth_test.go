package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/panagiotis1226/head-control/internal/store"
)

const goodPassword = "correct horse battery staple"

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := New(st, goodPassword, "", time.Hour, 24*time.Hour, false)
	m.baseDelay = time.Millisecond
	return m
}

// The limit must hold when every request arrives at the same moment: in
// 0.1.3 all of them passed the check before any failure was recorded.
func TestLoginLimitHoldsUnderConcurrency(t *testing.T) {
	m := newTestManager(t)
	const parallel = 200
	var verified, limited atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch m.Login(context.Background(), "203.0.113.7", "wrong") {
			case LoginBadPassword:
				verified.Add(1)
			case LoginRateLimited:
				limited.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := verified.Load(); got != perIPLimit {
		t.Fatalf("%d of %d parallel guesses were verified, want exactly %d", got, parallel, perIPLimit)
	}
	if got := limited.Load(); got != parallel-perIPLimit {
		t.Fatalf("%d requests were rate limited, want %d", got, parallel-perIPLimit)
	}
	if m.Login(context.Background(), "203.0.113.7", goodPassword) != LoginRateLimited {
		t.Fatal("a blocked source must stay blocked even with the right password")
	}
}

// One source burning its attempts — or many sources failing — must never
// stop a different source from logging in (0.1.3 blocked everyone after 20
// failures per minute).
func TestNoGlobalLockout(t *testing.T) {
	m := newTestManager(t)
	for i := 0; i < 60; i++ {
		ip := fmt.Sprintf("198.51.100.%d", i+1)
		if got := m.Login(context.Background(), ip, "wrong"); got != LoginBadPassword {
			t.Fatalf("attempt %d from %s: got %v", i, ip, got)
		}
	}
	if got := m.Login(context.Background(), "203.0.113.50", goodPassword); got != LoginOK {
		t.Fatalf("admin login after 60 foreign failures: got %v, want LoginOK", got)
	}
}

func TestSuccessfulLoginsAreNotCounted(t *testing.T) {
	m := newTestManager(t)
	for i := 0; i < perIPLimit*3; i++ {
		if got := m.Login(context.Background(), "203.0.113.9", goodPassword); got != LoginOK {
			t.Fatalf("login %d: got %v, want LoginOK", i, got)
		}
	}
	if m.Blocked("203.0.113.9") {
		t.Fatal("successful logins must not use up the allowance")
	}
}

func TestLimitWindowExpires(t *testing.T) {
	m := newTestManager(t)
	now := time.Now()
	m.now = func() time.Time { return now }
	for i := 0; i < perIPLimit; i++ {
		m.Login(context.Background(), "203.0.113.10", "wrong")
	}
	if !m.Blocked("203.0.113.10") {
		t.Fatal("expected the source to be blocked")
	}
	now = now.Add(limitWindow + time.Second)
	if m.Blocked("203.0.113.10") {
		t.Fatal("expected the block to lift after the window")
	}
	if got := m.Login(context.Background(), "203.0.113.10", goodPassword); got != LoginOK {
		t.Fatalf("got %v, want LoginOK", got)
	}
}

// A whole IPv6 /64 belongs to one subscriber and shares one allowance.
func TestIPv6SharesAllowancePer64(t *testing.T) {
	m := newTestManager(t)
	for i := 0; i < perIPLimit; i++ {
		ip := fmt.Sprintf("2001:db8:1:2::%d", i+1)
		if got := m.Login(context.Background(), ip, "wrong"); got != LoginBadPassword {
			t.Fatalf("attempt %d: got %v", i, got)
		}
	}
	if !m.Blocked("2001:db8:1:2:ffff::1") {
		t.Fatal("another address in the same /64 must be blocked")
	}
	if m.Blocked("2001:db8:1:3::1") {
		t.Fatal("a different /64 must not be blocked")
	}
}

// Loopback/private peers are usually many people behind one address.
func TestSharedPeersGetLargerAllowance(t *testing.T) {
	m := newTestManager(t)
	for i := 0; i < sharedPeerLimit; i++ {
		if got := m.Login(context.Background(), "172.18.0.1", "wrong"); got != LoginBadPassword {
			t.Fatalf("attempt %d: got %v", i, got)
		}
	}
	if got := m.Login(context.Background(), "172.18.0.1", "wrong"); got != LoginRateLimited {
		t.Fatalf("got %v, want LoginRateLimited", got)
	}
}

func TestFailureDelayGrowsUnderPressure(t *testing.T) {
	m := newTestManager(t)
	m.baseDelay = failureDelay
	var last time.Duration
	for i := 0; i < pressureAfter; i++ {
		last = m.recordFailure()
	}
	if last != failureDelay {
		t.Fatalf("delay within the first %d failures = %v, want %v", pressureAfter, last, failureDelay)
	}
	if got := m.recordFailure(); got != 2*failureDelay {
		t.Fatalf("delay after %d failures = %v, want %v", pressureAfter+1, got, 2*failureDelay)
	}
	for i := 0; i < 500; i++ {
		last = m.recordFailure()
	}
	if last != maxFailureDelay {
		t.Fatalf("delay under heavy pressure = %v, want the cap %v", last, maxFailureDelay)
	}
}

func TestSweepForgetsIdleSources(t *testing.T) {
	m := newTestManager(t)
	now := time.Now()
	m.now = func() time.Time { return now }
	m.Login(context.Background(), "203.0.113.20", "wrong")
	now = now.Add(2 * limitWindow)
	m.Blocked("203.0.113.21")
	m.mu.Lock()
	n := len(m.attempts)
	m.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sources still tracked after the window, want 0", n)
	}
}

// ---- sessions ----

func sessionCookie(t *testing.T, m *Manager) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	if _, err := m.StartSession(rec, ""); err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("StartSession set %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func alive(m *Manager, c *http.Cookie) bool {
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	return m.Session(httptest.NewRecorder(), req, "") != nil
}

// An active session must get its cookie re-issued when the server extends
// it; in 0.1.3 the cookie kept the expiry from login and the browser dropped
// it after 12h no matter what.
func TestCookieIsReissuedWhenSessionRenews(t *testing.T) {
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := New(st, goodPassword, "", 10*time.Minute, time.Hour, false) // 10 min left after login
	c := sessionCookie(t, m)

	// Same session, now looked up with a 12h sliding lifetime: it renews.
	m.lifetime = 12 * time.Hour
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	if m.Session(rec, req, "") == nil {
		t.Fatal("session not found")
	}
	set := rec.Result().Cookies()
	if len(set) != 1 || set[0].Value != c.Value {
		t.Fatalf("expected the session cookie to be re-issued, got %v", set)
	}
	if left := time.Until(set[0].Expires); left < 59*time.Minute || left > 61*time.Minute {
		t.Errorf("re-issued cookie expires in %v, want the 1h maximum age", left)
	}
	if !set[0].HttpOnly || set[0].SameSite != http.SameSiteLaxMode || set[0].Path != "/" {
		t.Errorf("re-issued cookie lost its attributes: %+v", set[0])
	}

	// Used again straight away: nothing to renew, no cookie churn.
	rec = httptest.NewRecorder()
	if m.Session(rec, req, "") == nil {
		t.Fatal("session not found on second use")
	}
	if n := len(rec.Result().Cookies()); n != 0 {
		t.Errorf("second use set %d cookies, want 0", n)
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	const hashA = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	const hashB = "$2a$10$abcdefghijklmnopqrstuuJ5Qz3b8m1H0xk2jv9l0dWq7cT1uYp6e"
	cases := []struct {
		name                       string
		pass1, hash1, pass2, hash2 string
		wantEndedOnSecondStart     bool
	}{
		{"same plaintext password", "one-password", "", "one-password", "", false},
		{"plaintext password changed", "one-password", "", "another-password", "", true},
		{"long plaintext password changed", strings.Repeat("a", 100) + "1", "", strings.Repeat("a", 100) + "2", "", true},
		{"same hash", "", hashA, "", hashA, false},
		{"hash changed", "", hashA, "", hashB, true},
		{"switched from password to hash", "one-password", "", "", hashA, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			first := New(st, tc.pass1, tc.hash1, time.Hour, 24*time.Hour, false)
			if ended, err := first.SyncCredential(); err != nil || ended {
				t.Fatalf("first start: ended=%v err=%v, want nothing ended", ended, err)
			}
			c := sessionCookie(t, first)

			second := New(st, tc.pass2, tc.hash2, time.Hour, 24*time.Hour, false)
			ended, err := second.SyncCredential()
			if err != nil {
				t.Fatal(err)
			}
			if ended != tc.wantEndedOnSecondStart {
				t.Fatalf("second start: ended=%v, want %v", ended, tc.wantEndedOnSecondStart)
			}
			if got := alive(second, c); got == tc.wantEndedOnSecondStart {
				t.Fatalf("session alive=%v after the second start, want %v", got, !tc.wantEndedOnSecondStart)
			}
			// A third start with the same credential must leave new sessions alone.
			c2 := sessionCookie(t, second)
			third := New(st, tc.pass2, tc.hash2, time.Hour, 24*time.Hour, false)
			if ended, _ := third.SyncCredential(); ended || !alive(third, c2) {
				t.Fatal("an unchanged credential ended sessions")
			}
		})
	}
}

// What is remembered about the credential must not contain the password.
func TestCredentialFingerprintHidesPassword(t *testing.T) {
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := New(st, "hunter2-plain", "", time.Hour, 24*time.Hour, false)
	if _, err := m.SyncCredential(); err != nil {
		t.Fatal(err)
	}
	stored, _ := st.GetKV(kvCredential)
	if stored == "" || strings.Contains(stored, "hunter2") || !strings.HasPrefix(stored, fpPlainPrefix+"$2") {
		t.Fatalf("unexpected stored fingerprint %q", stored)
	}
}

func TestLogoutAllEndsEverySession(t *testing.T) {
	m := newTestManager(t)
	a, b := sessionCookie(t, m), sessionCookie(t, m)
	rec := httptest.NewRecorder()
	if err := m.LogoutAll(rec, ""); err != nil {
		t.Fatal(err)
	}
	if alive(m, a) || alive(m, b) {
		t.Fatal("a session survived LogoutAll")
	}
	if set := rec.Result().Cookies(); len(set) != 1 || set[0].Value != "" || set[0].MaxAge >= 0 {
		t.Errorf("LogoutAll must clear this browser's cookie, got %v", set)
	}
}
