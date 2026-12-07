package store

import (
	"testing"
	"time"
)

func newSessionStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// setTimes rewrites a session's creation and expiry, relative to now.
func setTimes(t *testing.T, st *Store, token string, createdAgo, expiresIn time.Duration) {
	t.Helper()
	now := time.Now()
	if _, err := st.db.Exec(`UPDATE sessions SET created_at = ?, expires_at = ? WHERE token_hash = ?`,
		now.Add(-createdAgo).Unix(), now.Add(expiresIn).Unix(), hashToken(token)); err != nil {
		t.Fatal(err)
	}
}

func sessionCount(t *testing.T, st *Store) int {
	t.Helper()
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const (
	testLifetime = 12 * time.Hour
	testMaxAge   = 7 * 24 * time.Hour
)

func TestSessionFreshIsNotRenewed(t *testing.T) {
	st := newSessionStore(t)
	token, created, err := st.CreateSession(testLifetime)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.GetSession(token, testLifetime, testMaxAge)
	if err != nil || sess == nil {
		t.Fatalf("GetSession: %v, %v", sess, err)
	}
	if sess.Renewed {
		t.Error("a session used seconds after login must not be renewed again")
	}
	if sess.CSRFToken != created.CSRFToken {
		t.Error("CSRF token changed")
	}
}

func TestSessionSlidesWhenUsed(t *testing.T) {
	st := newSessionStore(t)
	token, _, _ := st.CreateSession(testLifetime)
	setTimes(t, st, token, 11*time.Hour, time.Hour) // logged in 11h ago, 1h left
	sess, err := st.GetSession(token, testLifetime, testMaxAge)
	if err != nil || sess == nil {
		t.Fatalf("GetSession: %v, %v", sess, err)
	}
	if !sess.Renewed {
		t.Fatal("expected the session to be renewed")
	}
	if left := time.Until(sess.ExpiresAt); left < testLifetime-time.Minute || left > testLifetime+time.Minute {
		t.Errorf("renewed expiry is %v away, want about %v", left, testLifetime)
	}
	// The new expiry is what the database holds, and a second use right away
	// does not write again.
	again, _ := st.GetSession(token, testLifetime, testMaxAge)
	if again == nil || again.Renewed || !again.ExpiresAt.Equal(sess.ExpiresAt) {
		t.Errorf("second lookup: %+v, want same expiry and no renewal", again)
	}
}

func TestSessionRenewalIsCappedAtMaxAge(t *testing.T) {
	st := newSessionStore(t)
	token, _, _ := st.CreateSession(testLifetime)
	setTimes(t, st, token, testMaxAge-2*time.Hour, 30*time.Minute) // 2h of total life left
	sess, _ := st.GetSession(token, testLifetime, testMaxAge)
	if sess == nil || !sess.Renewed {
		t.Fatalf("expected a renewed session, got %+v", sess)
	}
	if left := time.Until(sess.ExpiresAt); left > 2*time.Hour+time.Minute || left < 2*time.Hour-time.Minute {
		t.Errorf("expiry is %v away, want it capped at the 2h that remain", left)
	}
}

func TestSessionEndsAtMaxAgeEvenIfActive(t *testing.T) {
	st := newSessionStore(t)
	token, _, _ := st.CreateSession(testLifetime)
	setTimes(t, st, token, testMaxAge+time.Minute, 6*time.Hour) // still "unexpired" by sliding time
	sess, err := st.GetSession(token, testLifetime, testMaxAge)
	if err != nil || sess != nil {
		t.Fatalf("a session past its maximum age must be rejected, got %+v, %v", sess, err)
	}
	if n := sessionCount(t, st); n != 0 {
		t.Errorf("%d session rows left, want the dead session deleted", n)
	}
}

func TestSessionExpiresWhenIdle(t *testing.T) {
	st := newSessionStore(t)
	token, _, _ := st.CreateSession(testLifetime)
	setTimes(t, st, token, 13*time.Hour, -time.Minute)
	if sess, _ := st.GetSession(token, testLifetime, testMaxAge); sess != nil {
		t.Fatalf("an idle-expired session must be rejected, got %+v", sess)
	}
	if n := sessionCount(t, st); n != 0 {
		t.Errorf("%d session rows left, want 0", n)
	}
}

func TestDeleteAllSessions(t *testing.T) {
	st := newSessionStore(t)
	a, _, _ := st.CreateSession(testLifetime)
	b, _, _ := st.CreateSession(testLifetime)
	if err := st.DeleteAllSessions(); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{a, b} {
		if sess, _ := st.GetSession(tok, testLifetime, testMaxAge); sess != nil {
			t.Error("session survived DeleteAllSessions")
		}
	}
}
