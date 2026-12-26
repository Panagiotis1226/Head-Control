package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/panagiotis1226/head-control/internal/config"
	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/hsclient/hstest"
	"github.com/panagiotis1226/head-control/internal/store"
)

const testPassword = "correct-horse-battery"

type testEnv struct {
	t     *testing.T
	fake  *hstest.Fake
	srv   *httptest.Server
	csrf  string
	http  *http.Client
	inner *Server
}

func newTestEnv(t *testing.T, mutate func(*config.Config)) *testEnv {
	t.Helper()
	fake := hstest.New("hskey-api-uipfx-secret")
	t.Cleanup(fake.Close)

	cfg := &config.Config{
		HeadscaleURL:       fake.URL(),
		APIKey:             "hskey-api-uipfx-secret",
		AdminPassword:      testPassword,
		CookieSecure:       false, // httptest is plain HTTP
		SessionLifetime:    time.Hour,
		SessionMaxLifetime: 24 * time.Hour,
		PolicyMode:         "auto",
		HealthInterval:     time.Hour,
		PublicServerURL:    fake.URL(),
	}
	if mutate != nil {
		mutate(cfg)
	}

	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	hs, err := hsclient.New(cfg.HeadscaleURL, cfg.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	inner := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), hs, st)
	srv := httptest.NewServer(inner.Handler())
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{t: t, fake: fake, srv: srv, http: &http.Client{Jar: jar}, inner: inner}
}

func (e *testEnv) login() {
	e.t.Helper()
	resp := e.do("POST", "/api/auth/login", map[string]string{"password": testPassword}, false)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("login failed: %d %s", resp.StatusCode, body)
	}
	var out struct {
		CSRFToken string `json:"csrfToken"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	e.csrf = out.CSRFToken
}

func (e *testEnv) do(method, path string, body any, withCSRF bool) *http.Response {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withCSRF {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	resp, err := e.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer resp.Body.Close()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAuthFlowAndCSRF(t *testing.T) {
	env := newTestEnv(t, nil)

	// Unauthenticated API calls are rejected.
	resp := env.do("GET", "/api/hs/nodes", nil, false)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Wrong password → 401.
	resp = env.do("POST", "/api/auth/login", map[string]string{"password": "wrong"}, false)
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 for bad password, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	env.login()

	// Reads work with a session.
	resp = env.do("GET", "/api/hs/nodes", nil, false)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 after login, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Mutations without CSRF are rejected.
	resp = env.do("POST", "/api/hs/users", map[string]string{"name": "alice"}, false)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 without CSRF, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// With CSRF they succeed.
	resp = env.do("POST", "/api/hs/users", map[string]string{"name": "alice"}, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 with CSRF, got %d: %s", resp.StatusCode, body)
	}
	resp.Body.Close()
}

// loginFrom posts a login as if it arrived through a trusted reverse proxy
// on behalf of clientIP.
func (e *testEnv) loginFrom(clientIP, password string) int {
	e.t.Helper()
	buf, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequest("POST", e.srv.URL+"/api/auth/login", bytes.NewReader(buf))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if clientIP != "" {
		req.Header.Set("X-Forwarded-For", clientIP)
	}
	resp, err := e.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func trustLoopback(c *config.Config) {
	c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
}

func TestLoginRateLimit(t *testing.T) {
	env := newTestEnv(t, trustLoopback)
	for i := 0; i < 5; i++ {
		if code := env.loginFrom("203.0.113.7", "wrong"); code != 401 {
			t.Fatalf("attempt %d: expected 401, got %d", i, code)
		}
	}
	if code := env.loginFrom("203.0.113.7", testPassword); code != 429 {
		t.Fatalf("expected 429 after 5 failures, got %d", code)
	}
	// Someone else is not affected by that source being blocked.
	if code := env.loginFrom("203.0.113.8", testPassword); code != 200 {
		t.Fatalf("expected another client to log in, got %d", code)
	}
}

// Without TRUSTED_PROXIES the header is ignored: a client cannot pick a new
// address for every guess to dodge the limit.
func TestForwardedForIgnoredFromUntrustedPeer(t *testing.T) {
	env := newTestEnv(t, nil)
	got := map[string]bool{}
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest("POST", "/api/auth/login", nil)
		req.RemoteAddr = "192.168.1.50:40000"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		got[env.inner.clientIP(req)] = true
	}
	if len(got) != 1 || !got["192.168.1.50"] {
		t.Fatalf("client address followed the spoofed header: %v", got)
	}
}

func TestClientIPBehindTrustedProxies(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.0.0.5/32")}
	})
	cases := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"no header", "172.18.0.2:1234", nil, "172.18.0.2"},
		{"single hop", "172.18.0.2:1234", []string{"203.0.113.9"}, "203.0.113.9"},
		{"client-supplied prefix is ignored", "172.18.0.2:1234", []string{"1.2.3.4, 203.0.113.9"}, "203.0.113.9"},
		{"chain of trusted proxies", "172.18.0.2:1234", []string{"203.0.113.9, 10.0.0.5"}, "203.0.113.9"},
		{"several header lines", "172.18.0.2:1234", []string{"1.2.3.4", "203.0.113.9"}, "203.0.113.9"},
		{"only trusted hops", "172.18.0.2:1234", []string{"10.0.0.5"}, "172.18.0.2"},
		{"malformed entry", "172.18.0.2:1234", []string{"203.0.113.9, nonsense"}, "172.18.0.2"},
		{"ipv4-mapped peer", "[::ffff:172.18.0.2]:1234", []string{"203.0.113.9"}, "203.0.113.9"},
		{"untrusted peer", "198.51.100.1:1234", []string{"203.0.113.9"}, "198.51.100.1"},
		{"ipv6 client", "172.18.0.2:1234", []string{"2001:db8::1"}, "2001:db8::1"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("POST", "/api/auth/login", nil)
		req.RemoteAddr = tc.remote
		for _, v := range tc.xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		if got := env.inner.clientIP(req); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// HSTS follows COOKIE_SECURE; plain-HTTP installs must not get it.
func TestHSTSFollowsCookieSecure(t *testing.T) {
	for _, secure := range []bool{false, true} {
		env := newTestEnv(t, func(c *config.Config) { c.CookieSecure = secure })
		resp := env.do("GET", "/api/auth/session", nil, false)
		resp.Body.Close()
		got := resp.Header.Get("Strict-Transport-Security")
		if secure && got == "" {
			t.Error("COOKIE_SECURE=true: expected a Strict-Transport-Security header")
		}
		if !secure && got != "" {
			t.Errorf("COOKIE_SECURE=false: unexpected Strict-Transport-Security %q", got)
		}
	}
}

// Plain-HTTP use (COOKIE_SECURE=false) must keep working end to end.
func TestPlainHTTPLoginStillWorks(t *testing.T) {
	env := newTestEnv(t, nil) // CookieSecure false, no proxy settings
	env.login()
	resp := env.do("GET", "/api/meta", nil, false)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authenticated request over plain HTTP: got %d", resp.StatusCode)
	}
}

func TestLoginBodyIsCapped(t *testing.T) {
	env := newTestEnv(t, nil)
	resp := env.do("POST", "/api/auth/login", map[string]string{"password": strings.Repeat("x", 2*maxLoginBody)}, false)
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("oversized login body: got %d, want 400", resp.StatusCode)
	}
}

func TestGuardedRouteMerge(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	user := env.fake.AddUser("alice")
	node := env.fake.AddNode(user, "router", "10.0.0.0/24", "192.168.1.0/24")

	// Approve one route with a correct expectation.
	resp := env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{
		"approve":          []string{"10.0.0.0/24"},
		"revoke":           []string{},
		"expectedApproved": []string{},
	}, true)
	out := decode[struct {
		Node hsclient.Node `json:"node"`
	}](t, resp)
	if len(out.Node.ApprovedRoutes) != 1 || out.Node.ApprovedRoutes[0] != "10.0.0.0/24" {
		t.Fatalf("unexpected approved: %v", out.Node.ApprovedRoutes)
	}

	// Stale expectation → 409 with the fresh node.
	resp = env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{
		"approve":          []string{"192.168.1.0/24"},
		"revoke":           []string{},
		"expectedApproved": []string{}, // stale: 10.0.0.0/24 is now approved
	}, true)
	if resp.StatusCode != 409 {
		t.Fatalf("expected 409 on stale expectation, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestPolicyDatabaseModeSave(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()

	resp := env.do("PUT", "/api/policy", map[string]string{
		"policy": `{"acls":[{"action":"accept","src":["group:eng"],"dst":["*:*"]}]}`,
	}, true)
	out := decode[struct {
		Mode     string `json:"mode"`
		Reloaded bool   `json:"reloaded"`
	}](t, resp)
	if out.Mode != "database" || !out.Reloaded {
		t.Fatalf("expected database-mode immediate save, got %+v", out)
	}

	// Invalid policy is rejected by the pre-save check.
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": `{"acls":[{"src":["INVALID"]}]}`}, true)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid policy, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// History recorded the save.
	resp = env.do("GET", "/api/policy/versions", nil, false)
	hist := decode[struct {
		Versions []store.PolicyVersion `json:"versions"`
	}](t, resp)
	if len(hist.Versions) == 0 {
		t.Fatal("expected at least one policy version")
	}
}

// A fresh database-mode headscale that never had a policy set errors on
// GET /api/v1/policy; the UI must see an empty editable policy instead.
func TestPolicyEmptyDatabaseIsEditable(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Policy = ""
	env.fake.Mu.Unlock()
	env.login()

	resp := env.do("GET", "/api/policy", nil, false)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 for never-set policy, got %d: %s", resp.StatusCode, body)
	}
	state := decode[struct {
		Policy   string `json:"policy"`
		Writable bool   `json:"writable"`
	}](t, resp)
	if state.Policy != "" || !state.Writable {
		t.Fatalf("expected empty writable policy, got %+v", state)
	}
}

func TestPolicyFileModeFallback(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.hujson")
	os.WriteFile(policyPath, []byte(`{"acls":[]}`), 0o644)

	env := newTestEnv(t, func(c *config.Config) {
		c.PolicyFilePath = policyPath
	})
	env.fake.Mu.Lock()
	env.fake.PolicyMode = "file"
	env.fake.Policy = `{"acls":[]}`
	env.fake.Mu.Unlock()
	env.login()

	// GET reports file mode capabilities.
	resp := env.do("GET", "/api/policy", nil, false)
	state := decode[struct {
		Mode         string `json:"mode"`
		FileMounted  bool   `json:"fileMounted"`
		FileWritable bool   `json:"fileWritable"`
		Writable     bool   `json:"writable"`
	}](t, resp)
	if !state.FileMounted || !state.FileWritable {
		t.Fatalf("file capabilities wrong: %+v", state)
	}

	// Save writes the file and reports reload pending (no docker integration).
	newPolicy := `{"acls":[{"action":"accept","src":["tag:web"],"dst":["tag:db:5432"]}]}`
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": newPolicy}, true)
	out := decode[struct {
		Mode          string `json:"mode"`
		ReloadPending bool   `json:"reloadPending"`
	}](t, resp)
	if out.Mode != "file" || !out.ReloadPending {
		t.Fatalf("expected file-mode reload-pending save, got %+v", out)
	}
	onDisk, _ := os.ReadFile(policyPath)
	if string(onDisk) != newPolicy {
		t.Fatalf("policy file not updated: %s", onDisk)
	}
	// A backup of the previous content exists.
	if _, err := os.Stat(policyPath + ".bak"); err != nil {
		t.Fatalf("expected .bak: %v", err)
	}

	// The pending reload must survive a page refresh. In file mode headscale
	// answers GetPolicy with the file on disk, so comparing against it (as
	// 0.1.3 did) always looked "in sync"; mirror that here.
	env.fake.Mu.Lock()
	env.fake.Policy = newPolicy
	env.fake.Mu.Unlock()
	pending := func(path string) bool {
		t.Helper()
		return decode[struct {
			ReloadPending bool `json:"reloadPending"`
		}](t, env.do("GET", path, nil, false)).ReloadPending
	}
	if !pending("/api/policy") || !pending("/api/policy/model") {
		t.Fatal("reload must stay pending until headscale was reloaded")
	}

	// Confirming the manual reload needs CSRF and clears the state.
	resp = env.do("POST", "/api/policy/reload-confirmed", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("reload-confirmed without CSRF: got %d, want 403", resp.StatusCode)
	}
	resp = env.do("POST", "/api/policy/reload-confirmed", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("reload-confirmed: got %d", resp.StatusCode)
	}
	if pending("/api/policy") || pending("/api/policy/model") {
		t.Fatal("reload still pending after it was confirmed")
	}
}

// "Log out everywhere" ends the sessions of every browser, not just this one.
func TestLogoutEverywhere(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()

	// A second browser with its own session.
	jar, _ := cookiejar.New(nil)
	other := &testEnv{t: t, fake: env.fake, srv: env.srv, http: &http.Client{Jar: jar}, inner: env.inner}
	other.login()

	status := func(e *testEnv) int {
		resp := e.do("GET", "/api/meta", nil, false)
		resp.Body.Close()
		return resp.StatusCode
	}
	if status(env) != 200 || status(other) != 200 {
		t.Fatal("both browsers should be logged in")
	}

	resp := env.do("POST", "/api/auth/logout-all", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("logout-all without CSRF: got %d, want 403", resp.StatusCode)
	}
	resp = env.do("POST", "/api/auth/logout-all", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("logout-all: got %d", resp.StatusCode)
	}
	if status(env) != 401 || status(other) != 401 {
		t.Fatalf("after logout-all: this browser %d, other browser %d, want 401 for both", status(env), status(other))
	}
	// Logging in again works and the action is in the audit log.
	env.login()
	audit := decode[struct {
		Entries []struct {
			Action string `json:"action"`
		} `json:"entries"`
	}](t, env.do("GET", "/api/audit?action=auth.", nil, false))
	found := false
	for _, e := range audit.Entries {
		found = found || e.Action == "auth.logout_all"
	}
	if !found {
		t.Fatalf("expected an auth.logout_all audit entry, got %+v", audit.Entries)
	}
}

func TestSelfLockoutGuard(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()

	// The fake accepts any expire for known prefixes; seed the UI's own key.
	env.fake.Mu.Lock()
	now := time.Now().UTC()
	env.fake.APIKeys = append(env.fake.APIKeys, &hsclient.APIKey{ID: "77", Prefix: "uipfx", CreatedAt: &now})
	env.fake.Mu.Unlock()

	resp := env.do("POST", "/api/hs/apikeys/expire", map[string]any{"prefix": "uipfx"}, true)
	if resp.StatusCode != 409 {
		t.Fatalf("expected 409 self-lockout guard, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Addressing the same key by id must not skip the guard.
	resp = env.do("POST", "/api/hs/apikeys/expire", map[string]any{"id": "77"}, true)
	if resp.StatusCode != 409 {
		t.Fatalf("expire by id: expected 409 self-lockout guard, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	env.fake.Mu.Lock()
	expired := env.fake.APIKeys[len(env.fake.APIKeys)-1].Expiration != nil
	env.fake.APIKeys = append(env.fake.APIKeys, &hsclient.APIKey{ID: "78", Prefix: "other", CreatedAt: &now})
	env.fake.Mu.Unlock()
	if expired {
		t.Fatal("the UI's own key was expired despite the guard")
	}
	// Another key by id is expired without ceremony.
	resp = env.do("POST", "/api/hs/apikeys/expire", map[string]any{"id": "78"}, true)
	if resp.StatusCode != 200 {
		t.Fatalf("expire another key by id: got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = env.do("POST", "/api/hs/apikeys/expire", map[string]any{"prefix": "uipfx", "confirmSelfLockout": true}, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 with confirmation, got %d: %s", resp.StatusCode, body)
	}
	resp.Body.Close()
}

func TestPreAuthKeyCreateReturnsSecretOnceAndAuditsWithoutIt(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	user := env.fake.AddUser("alice")

	resp := env.do("POST", "/api/hs/preauthkeys", map[string]any{
		"user": user.ID, "reusable": true, "label": "build farm",
	}, true)
	out := decode[struct {
		PreAuthKey hsclient.PreAuthKey `json:"preAuthKey"`
	}](t, resp)
	if out.PreAuthKey.Key == "" {
		t.Fatal("create must return the full secret")
	}

	// The audit trail must never contain the secret.
	resp = env.do("GET", "/api/audit", nil, false)
	audit := decode[struct {
		Entries []store.AuditEntry `json:"entries"`
	}](t, resp)
	if len(audit.Entries) == 0 {
		t.Fatal("expected audit entries")
	}
	for _, e := range audit.Entries {
		blob, _ := json.Marshal(e)
		if bytes.Contains(blob, []byte(out.PreAuthKey.Key)) {
			t.Fatalf("audit entry leaks the key secret: %s", blob)
		}
	}
}

func TestBasePathServing(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.BasePath = "/admin" })

	// API answers under the base path...
	resp, err := http.Get(env.srv.URL + "/admin/api/auth/session")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 under /admin, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// ...and not at the root.
	req, _ := http.NewRequest("GET", env.srv.URL+"/api/auth/session", nil)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == 200 {
		t.Fatal("root path should not serve the API when BASE_PATH is set")
	}
	resp.Body.Close()
}

func TestRegistrationHandoffs(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	env.fake.AddUser("alice")
	env.fake.Mu.Lock()
	env.fake.PendingAuth["hskey-reg-xyz123"] = true
	env.fake.Mu.Unlock()

	// A full registration URL is accepted and the auth ID extracted.
	resp := env.do("POST", "/api/hs/register", map[string]any{
		"user": "alice", "authId": "https://hs.example.com/register/hskey-reg-xyz123",
	}, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("register failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()

	// The handoff history recorded it.
	resp = env.do("GET", "/api/handoffs", nil, false)
	out := decode[struct {
		Handoffs []store.Handoff `json:"handoffs"`
	}](t, resp)
	if len(out.Handoffs) != 1 || out.Handoffs[0].AuthID != "hskey-reg-xyz…" || out.Handoffs[0].Status != "ok" {
		t.Fatalf("unexpected handoffs: %+v", out.Handoffs)
	}
}

// ---- ACLs Beta structured model ----

const modelFixture = `// hand-written policy, keep me
{
  "groups": {
    "group:eng": ["alice@"],
  },
  "acls": [
    // eng to web
    {"action": "accept", "src": ["group:eng"], "dst": ["tag:web:443"]},
    // legacy allow-all
    {"action": "accept", "src": ["*"], "dst": ["*:*"]},
  ],
  "ssh": [
    {"action": "accept", "src": ["group:eng"], "dst": ["autogroup:member"], "users": ["autogroup:nonroot"]},
  ],
}
`

type modelRuleJSON struct {
	ID          string   `json:"id"`
	Action      string   `json:"action"`
	Proto       string   `json:"proto,omitempty"`
	Src         []string `json:"src"`
	Dst         []string `json:"dst"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Enabled     bool     `json:"enabled"`
}

type modelJSON struct {
	Hash          string              `json:"hash"`
	Mode          string              `json:"mode"`
	Writable      bool                `json:"writable"`
	Groups        map[string][]string `json:"groups"`
	TagOwners     map[string][]string `json:"tagOwners"`
	Hosts         map[string]string   `json:"hosts"`
	Rules         []modelRuleJSON     `json:"rules"`
	OtherSections []string            `json:"otherSections"`
}

func (e *testEnv) getModel() modelJSON {
	e.t.Helper()
	resp := e.do("GET", "/api/policy/model", nil, false)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("GET model: %d %s", resp.StatusCode, body)
	}
	return decode[modelJSON](e.t, resp)
}

func (e *testEnv) putModel(m modelJSON, comment string) *http.Response {
	e.t.Helper()
	rules := make([]map[string]any, 0, len(m.Rules))
	for _, r := range m.Rules {
		row := map[string]any{"action": r.Action, "src": r.Src, "dst": r.Dst, "name": r.Name, "description": r.Description, "enabled": r.Enabled}
		if r.Proto != "" {
			row["proto"] = r.Proto
		}
		rules = append(rules, row)
	}
	return e.do("PUT", "/api/policy/model", map[string]any{
		"baseHash": m.Hash, "comment": comment,
		"groups": m.Groups, "tagOwners": m.TagOwners, "hosts": m.Hosts, "rules": rules,
	}, true)
}

func (e *testEnv) fakePolicy() string {
	e.fake.Mu.Lock()
	defer e.fake.Mu.Unlock()
	return e.fake.Policy
}

func TestPolicyModelRoundTrip(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Policy = modelFixture
	env.fake.Mu.Unlock()
	env.login()

	m := env.getModel()
	// ssh is an editable section now, so nothing is left over.
	if len(m.Rules) != 2 || len(m.Groups) != 1 || len(m.OtherSections) != 0 {
		t.Fatalf("unexpected model: %+v", m)
	}
	if m.Rules[0].ID == "" || !m.Rules[0].Enabled || m.Hash == "" || len(m.TagOwners) != 0 || len(m.Hosts) != 0 {
		t.Fatalf("model fields wrong: %+v", m)
	}

	// Disable + name rule 2, add a group, add a tag owner.
	m.Rules[1].Enabled = false
	m.Rules[1].Name = "Old allow-all"
	m.Rules[0].Description = "web tier"
	m.Groups["group:sec"] = []string{"dave@"}
	m.TagOwners = map[string][]string{"tag:web": {"group:eng"}}
	resp := env.putModel(m, "first structured save")
	out := decode[struct {
		Mode          string `json:"mode"`
		PolicyChanged bool   `json:"policyChanged"`
		VersionID     int64  `json:"versionId"`
	}](t, resp)
	if resp.StatusCode != 200 || !out.PolicyChanged || out.Mode != "database" || out.VersionID == 0 {
		t.Fatalf("unexpected save result: %d %+v", resp.StatusCode, out)
	}
	live := env.fakePolicy()
	for _, want := range []string{"// hand-written policy, keep me", "// eng to web", `"ssh"`, `"group:sec": ["dave@"]`, `"tag:web": ["group:eng"]`} {
		if !strings.Contains(live, want) {
			t.Fatalf("live policy lost %q:\n%s", want, live)
		}
	}
	if strings.Contains(live, `"dst": ["*:*"]`) {
		t.Fatalf("disabled rule should be removed from the live policy:\n%s", live)
	}

	// GET shows the disabled rule at its position with its name; metadata stuck.
	m = env.getModel()
	if len(m.Rules) != 2 || m.Rules[1].Enabled || m.Rules[1].Name != "Old allow-all" || m.Rules[0].Description != "web tier" {
		t.Fatalf("disabled rule not merged back: %+v", m.Rules)
	}
	if len(m.Groups) != 2 || len(m.TagOwners) != 1 {
		t.Fatalf("sections not updated: %+v", m)
	}

	// Metadata-only change: no headscale call, no new version.
	resp = env.do("GET", "/api/policy/versions", nil, false)
	before := len(decode[struct {
		Versions []store.PolicyVersion `json:"versions"`
	}](t, resp).Versions)
	m.Rules[0].Name = "Eng to web"
	resp = env.putModel(m, "")
	out2 := decode[struct {
		PolicyChanged bool `json:"policyChanged"`
	}](t, resp)
	if resp.StatusCode != 200 || out2.PolicyChanged {
		t.Fatalf("metadata-only save should not change the policy: %d %+v", resp.StatusCode, out2)
	}
	resp = env.do("GET", "/api/policy/versions", nil, false)
	after := len(decode[struct {
		Versions []store.PolicyVersion `json:"versions"`
	}](t, resp).Versions)
	if after != before {
		t.Fatalf("metadata-only save created a version (%d -> %d)", before, after)
	}

	// Re-enable: the rule returns to the live policy.
	m = env.getModel()
	m.Rules[1].Enabled = true
	resp = env.putModel(m, "re-enable")
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("re-enable failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	if !strings.Contains(env.fakePolicy(), `"dst": ["*:*"]`) {
		t.Fatalf("re-enabled rule missing:\n%s", env.fakePolicy())
	}
	m = env.getModel()
	if len(m.Rules) != 2 || !m.Rules[1].Enabled || m.Rules[1].Name != "Old allow-all" || m.Rules[0].Name != "Eng to web" {
		t.Fatalf("names lost after re-enable: %+v", m.Rules)
	}
}

func TestPolicyModelConflict(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Policy = modelFixture
	env.fake.Mu.Unlock()
	env.login()

	m := env.getModel()
	good := m.Hash
	m.Hash = "stale"
	resp := env.putModel(m, "")
	if resp.StatusCode != 409 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 409, got %d %s", resp.StatusCode, body)
	}
	conflict := decode[struct {
		Error   struct{ Code string }
		Current modelJSON `json:"current"`
	}](t, resp)
	if conflict.Error.Code != "conflict" || conflict.Current.Hash != good || len(conflict.Current.Rules) != 2 {
		t.Fatalf("conflict body wrong: %+v", conflict)
	}

	// force bypasses the check.
	resp = env.do("PUT", "/api/policy/model", map[string]any{
		"baseHash": "stale", "force": true,
		"groups": map[string][]string{"group:eng": {"alice@", "bob@"}},
	}, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("force save failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	if !strings.Contains(env.fakePolicy(), `"bob@"`) {
		t.Fatalf("force save not applied:\n%s", env.fakePolicy())
	}
}

func TestPolicyModelErrors(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()

	// Unsupported shape → 422.
	env.fake.Mu.Lock()
	env.fake.Policy = `{"acls":[{"action":"accept","src":[1],"dst":["*:*"]}]}`
	env.fake.Mu.Unlock()
	resp := env.do("GET", "/api/policy/model", nil, false)
	if resp.StatusCode != 422 {
		t.Fatalf("expected 422 for unsupported policy, got %d", resp.StatusCode)
	}
	e := decode[struct {
		Error struct{ Code, Message string }
	}](t, resp)
	if e.Error.Code != "model_unsupported" || !strings.Contains(e.Error.Message, "acls[0]") {
		t.Fatalf("unexpected error body: %+v", e)
	}

	// Shape validation → 400 with the field path.
	env.fake.Mu.Lock()
	env.fake.Policy = `{"acls":[]}`
	env.fake.Mu.Unlock()
	m := env.getModel()
	resp = env.do("PUT", "/api/policy/model", map[string]any{
		"baseHash": m.Hash,
		"rules":    []map[string]any{{"action": "deny", "src": []string{"a@"}, "dst": []string{"*:*"}, "enabled": true}},
	}, true)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
	e = decode[struct {
		Error struct{ Code, Message string }
	}](t, resp)
	if e.Error.Code != "model_invalid" || !strings.Contains(e.Error.Message, "rules[0].action") {
		t.Fatalf("unexpected validation error: %+v", e)
	}

	// Headscale's own check rejects → 400 invalid_argument, nothing written.
	resp = env.do("PUT", "/api/policy/model", map[string]any{
		"baseHash": m.Hash,
		"rules":    []map[string]any{{"action": "accept", "src": []string{"INVALID"}, "dst": []string{"*:*"}, "enabled": true}},
	}, true)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 from headscale check, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	if env.fakePolicy() != `{"acls":[]}` {
		t.Fatalf("policy must be untouched after a failed check: %s", env.fakePolicy())
	}

	// Empty database-mode policy: model is empty and editable.
	env.fake.Mu.Lock()
	env.fake.Policy = ""
	env.fake.Mu.Unlock()
	m = env.getModel()
	if len(m.Rules) != 0 || !m.Writable {
		t.Fatalf("expected empty writable model: %+v", m)
	}
	m.Groups = map[string][]string{"group:eng": {"alice@"}}
	m.Rules = []modelRuleJSON{{Action: "accept", Src: []string{"group:eng"}, Dst: []string{"*:*"}, Enabled: true}}
	resp = env.putModel(m, "bootstrap")
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("bootstrap save failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	if !strings.Contains(env.fakePolicy(), "\n") || !strings.Contains(env.fakePolicy(), `"group:eng"`) {
		t.Fatalf("fresh policy should be multi-line and contain the group:\n%s", env.fakePolicy())
	}
}

// Policies written with "ACLs"/"Groups" (headscale matches keys
// case-insensitively) must be patched in place, not given a lower-case twin.
func TestPolicyModelMixedCaseKeys(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Policy = `{
  "Groups": {"group:eng": ["alice@"]},
  "ACLs": [
    {"action": "accept", "src": ["group:eng"], "dst": ["*:*"]},
  ],
}`
	env.fake.Mu.Unlock()
	env.login()

	// The fake behaves like headscale: duplicate keys are rejected.
	resp := env.do("PUT", "/api/policy", map[string]string{"policy": `{"acls": [], "ACLs": []}`}, true)
	if resp.StatusCode != 400 {
		t.Fatalf("fake should reject duplicate keys, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	m := env.getModel()
	if len(m.Rules) != 1 || len(m.Groups) != 1 || len(m.OtherSections) != 0 {
		t.Fatalf("mixed-case sections not recognised: %+v", m)
	}
	m.Rules = append(m.Rules, modelRuleJSON{Action: "accept", Src: []string{"alice@"}, Dst: []string{"group:eng:22"}, Name: "test", Enabled: true})
	resp = env.putModel(m, "")
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("save failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	live := env.fakePolicy()
	if strings.Contains(live, `"acls"`) || strings.Count(live, `"ACLs"`) != 1 || !strings.Contains(live, `"group:eng:22"`) {
		t.Fatalf("expected the rule appended under the existing ACLs key:\n%s", live)
	}
}

// The structured editor reads and writes every policy section, and leaves
// "#" metadata members (ignored by headscale >= 0.29.4) in place.
func TestPolicyModelAllSections(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Policy = `{
  "#owner": "ops",
  "ACLs": [
    {"Action": "accept", "src": ["*"], "dst": ["*:*"]},
  ],
  "nodeAttrs": [
    { "target": ["*"], "attr": ["drive:share", "drive:access"] },
  ],
  "grants": [
    {"src": ["*"], "dst": ["*"], "app": {"tailscale.com/cap/drive": [{"shares": ["*"], "access": "rw"}]}},
  ],
}`
	env.fake.Mu.Unlock()
	env.login()

	type state struct {
		Hash                string              `json:"hash"`
		Rules               []modelRuleJSON     `json:"rules"`
		Grants              []json.RawMessage   `json:"grants"`
		SSH                 []json.RawMessage   `json:"ssh"`
		NodeAttrs           []json.RawMessage   `json:"nodeAttrs"`
		Tests               []json.RawMessage   `json:"tests"`
		SSHTests            []json.RawMessage   `json:"sshTests"`
		AutoApprovers       map[string]any      `json:"autoApprovers"`
		RandomizeClientPort bool                `json:"randomizeClientPort"`
		OtherSections       []string            `json:"otherSections"`
		Groups              map[string][]string `json:"groups"`
	}
	resp := env.do("GET", "/api/policy/model", nil, false)
	st := decode[state](t, resp)
	if len(st.NodeAttrs) != 1 || len(st.Grants) != 1 || len(st.SSH) != 0 || len(st.OtherSections) != 0 || st.Tests == nil {
		t.Fatalf("unexpected model: %+v", st)
	}
	if string(st.NodeAttrs[0]) != `{"attr":["drive:share","drive:access"],"target":["*"]}` {
		t.Fatalf("nodeAttr not canonical: %s", st.NodeAttrs[0])
	}

	rules := []map[string]any{}
	for _, r := range st.Rules {
		rules = append(rules, map[string]any{"action": r.Action, "src": r.Src, "dst": r.Dst, "name": r.Name, "description": r.Description, "enabled": r.Enabled})
	}
	body := map[string]any{
		"baseHash": st.Hash, "groups": map[string][]string{}, "tagOwners": map[string][]string{}, "hosts": map[string]string{},
		"rules":     rules,
		"grants":    st.Grants,
		"nodeAttrs": []json.RawMessage{st.NodeAttrs[0], json.RawMessage(`{"target":["*"],"attr":["magicdns-aaaa"]}`)},
		"ssh":       []json.RawMessage{json.RawMessage(`{"action":"accept","src":["autogroup:member"],"dst":["autogroup:self"],"users":["autogroup:nonroot"]}`)},
		"tests":     []json.RawMessage{},
		"sshTests":  []json.RawMessage{},
		"autoApprovers": map[string]any{
			"routes":   map[string][]string{"10.0.0.0/24": {"tag:router"}},
			"exitNode": []string{"tag:exit"},
		},
		"randomizeClientPort": true,
	}
	resp = env.do("PUT", "/api/policy/model", body, true)
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("save failed: %d %s", resp.StatusCode, b)
	}
	resp.Body.Close()

	live := env.fakePolicy()
	for _, want := range []string{
		`"#owner": "ops"`, `"tailscale.com/cap/drive"`, `"magicdns-aaaa"`,
		`"autogroup:nonroot"`, `"10.0.0.0/24": ["tag:router"]`, `"randomizeClientPort": true`,
	} {
		if !strings.Contains(live, want) {
			t.Fatalf("live policy missing %s:\n%s", want, live)
		}
	}
	st2 := decode[state](t, env.do("GET", "/api/policy/model", nil, false))
	if len(st2.NodeAttrs) != 2 || len(st2.SSH) != 1 || !st2.RandomizeClientPort {
		t.Fatalf("round trip wrong: %+v", st2)
	}

	// A request that omits the new sections leaves them untouched (older UIs).
	resp = env.do("PUT", "/api/policy/model", map[string]any{"baseHash": st2.Hash, "groups": map[string][]string{"group:eng": {"alice@"}}}, true)
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("partial save failed: %d %s", resp.StatusCode, b)
	}
	resp.Body.Close()
	if live2 := env.fakePolicy(); !strings.Contains(live2, `"magicdns-aaaa"`) || !strings.Contains(live2, `"randomizeClientPort": true`) {
		t.Fatalf("omitted sections were changed:\n%s", live2)
	}
}

// The DNS page reads headscale's config.yaml; this pins the parsing of the
// keys it displays (guards YAML library upgrades).
func TestDNSConfigView(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfgYAML := `
server_url: https://hs.example.com
dns:
  magic_dns: true
  base_domain: tail.example.com
  override_local_dns: false
  nameservers:
    global:
      - 1.1.1.1
      - 2606:4700:4700::1111
    split:
      corp.example.com:
        - 10.0.0.53
  search_domains: [example.com]
  extra_records:
    - name: grafana.tail.example.com
      type: A
      value: 100.64.0.3
  extra_records_path: /etc/headscale/extra.json
`
	if err := os.WriteFile(path, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, func(c *config.Config) { c.ConfigPath = path })
	env.login()
	out := decode[struct {
		ConfigError string `json:"configError"`
		Config      struct {
			MagicDNS         *bool  `json:"magicDns"`
			BaseDomain       string `json:"baseDomain"`
			OverrideLocalDNS *bool  `json:"overrideLocalDns"`
			Nameservers      struct {
				Global []string            `json:"global"`
				Split  map[string][]string `json:"split"`
			} `json:"nameservers"`
			SearchDomains []string `json:"searchDomains"`
			ExtraRecords  []struct {
				Name, Type, Value string
			} `json:"extraRecords"`
			ExtraRecordsPath string `json:"extraRecordsPath"`
		} `json:"config"`
	}](t, env.do("GET", "/api/dns", nil, false))
	c := out.Config
	if out.ConfigError != "" {
		t.Fatalf("configError: %s", out.ConfigError)
	}
	if c.MagicDNS == nil || !*c.MagicDNS || c.OverrideLocalDNS == nil || *c.OverrideLocalDNS {
		t.Errorf("booleans not parsed: magicDns=%v overrideLocalDns=%v", c.MagicDNS, c.OverrideLocalDNS)
	}
	if c.BaseDomain != "tail.example.com" || c.ExtraRecordsPath != "/etc/headscale/extra.json" {
		t.Errorf("strings not parsed: %+v", c)
	}
	if len(c.Nameservers.Global) != 2 || c.Nameservers.Global[1] != "2606:4700:4700::1111" ||
		len(c.Nameservers.Split["corp.example.com"]) != 1 {
		t.Errorf("nameservers not parsed: %+v", c.Nameservers)
	}
	if len(c.SearchDomains) != 1 || len(c.ExtraRecords) != 1 || c.ExtraRecords[0].Value != "100.64.0.3" {
		t.Errorf("lists not parsed: %+v", c)
	}
}

// The raw editor sends the hash of the policy it loaded; a save is refused
// when the policy changed in the meantime instead of silently overwriting.
func TestRawPolicySaveConflict(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()

	const first = `{"acls":[{"action":"accept","src":["tag:a"],"dst":["tag:b:80"]}]}`
	resp := env.do("PUT", "/api/policy", map[string]string{"policy": first}, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("seeding the policy: %d", resp.StatusCode)
	}
	loaded := decode[struct {
		Policy string `json:"policy"`
		Hash   string `json:"hash"`
	}](t, env.do("GET", "/api/policy", nil, false))
	if loaded.Hash == "" {
		t.Fatal("GET /api/policy must return a hash")
	}

	// Someone else changes the policy (CLI, another tab, ACLs Beta).
	const theirs = `{"acls":[{"action":"accept","src":["tag:c"],"dst":["tag:d:443"]}]}`
	env.fake.Mu.Lock()
	env.fake.Policy = theirs
	env.fake.Mu.Unlock()

	const mine = `{"acls":[{"action":"accept","src":["tag:a"],"dst":["tag:b:8080"]}]}`
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": mine, "baseHash": loaded.Hash}, true)
	conflict := decode[struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Current struct {
			Policy string `json:"policy"`
		} `json:"current"`
	}](t, resp)
	if resp.StatusCode != 409 || conflict.Error.Code != "conflict" || conflict.Current.Policy != theirs {
		t.Fatalf("stale save: status %d, body %+v; want 409 conflict with the current policy", resp.StatusCode, conflict)
	}
	env.fake.Mu.Lock()
	served := env.fake.Policy
	env.fake.Mu.Unlock()
	if served != theirs {
		t.Fatal("a refused save must not change the policy")
	}

	// With the fresh hash the save goes through; without one it overwrites.
	fresh := decode[struct {
		Hash string `json:"hash"`
	}](t, env.do("GET", "/api/policy", nil, false))
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": mine, "baseHash": fresh.Hash}, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("save with the current hash: %d", resp.StatusCode)
	}
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": first}, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("save without a hash (explicit overwrite): %d", resp.StatusCode)
	}
}

// Logins are recorded in the audit log, with the source address and never
// the password; a blocked source gets one entry per window, not one per
// refused request.
func TestLoginsAreAudited(t *testing.T) {
	env := newTestEnv(t, trustLoopback)
	const attacker, admin = "203.0.113.7", "198.51.100.9"

	for i := 0; i < 5; i++ {
		if code := env.loginFrom(attacker, "wrong-guess-"+fmt.Sprint(i)); code != 401 {
			t.Fatalf("attempt %d: got %d", i, code)
		}
	}
	for i := 0; i < 4; i++ { // blocked now; hammering must not add entries
		if code := env.loginFrom(attacker, "wrong-guess"); code != 429 {
			t.Fatalf("blocked attempt %d: got %d", i, code)
		}
	}

	// The admin logs in from elsewhere and reads the audit log.
	buf, _ := json.Marshal(map[string]string{"password": testPassword})
	req, _ := http.NewRequest("POST", env.srv.URL+"/api/auth/login", bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", admin)
	resp, err := env.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("admin login: %d", resp.StatusCode)
	}

	raw := env.do("GET", "/api/audit?action=auth.", nil, false)
	body, _ := io.ReadAll(raw.Body)
	raw.Body.Close()
	if strings.Contains(string(body), "wrong-guess") || strings.Contains(string(body), testPassword) {
		t.Fatal("the audit log contains a submitted password")
	}
	var out struct {
		Entries []struct {
			Action, Summary, Outcome, Error string
		} `json:"entries"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, e := range out.Entries {
		count[e.Action]++
		switch e.Action {
		case "auth.login":
			if e.Outcome != "ok" || !strings.Contains(e.Summary, admin) {
				t.Errorf("auth.login entry: %+v", e)
			}
		case "auth.login_failed", "auth.login_blocked":
			if e.Outcome != "error" || !strings.Contains(e.Summary, attacker) || e.Error == "" {
				t.Errorf("%s entry: %+v", e.Action, e)
			}
		}
	}
	if count["auth.login"] != 1 || count["auth.login_failed"] != 5 || count["auth.login_blocked"] != 1 {
		t.Fatalf("audit entries %v, want 1 login, 5 failed, 1 blocked", count)
	}
}

// Settings points at an unlisted reverse proxy, and only then.
func TestProxyHint(t *testing.T) {
	hint := func(env *testEnv) string {
		t.Helper()
		return decode[struct {
			ProxyHint string `json:"proxyHint"`
		}](t, env.do("GET", "/api/meta", nil, false)).ProxyHint
	}

	// Direct access, no forwarded header: nothing to say.
	env := newTestEnv(t, nil)
	env.login()
	if h := hint(env); h != "" {
		t.Fatalf("direct access: unexpected proxy hint %q", h)
	}
	// A login arrives through something that adds X-Forwarded-For.
	if code := env.loginFrom("203.0.113.7", testPassword); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if h := hint(env); h != "127.0.0.1" && h != "::1" {
		t.Fatalf("expected the proxy's address as hint, got %q", h)
	}

	// With TRUSTED_PROXIES set there is nothing left to do.
	trusted := newTestEnv(t, trustLoopback)
	if code := trusted.loginFrom("203.0.113.7", testPassword); code != 200 {
		t.Fatalf("login: %d", code)
	}
	trusted.login()
	if h := hint(trusted); h != "" {
		t.Fatalf("with TRUSTED_PROXIES: unexpected proxy hint %q", h)
	}
}

// The database download holds Head-Control's history and nothing that lets
// someone log in; uploading it again brings the history back.
func TestBackupDownloadAndRestore(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.DataDir = t.TempDir() })

	// Not without a session, and a restore not without the CSRF token.
	for _, path := range []string{"/api/backup/database", "/api/backup/export"} {
		resp := env.do("GET", path, nil, false)
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("%s without a session: %d, want 401", path, resp.StatusCode)
		}
	}
	env.login()
	env.fake.AddUser("alice")
	env.do("POST", "/api/hs/users", map[string]any{"name": "bob"}, true).Body.Close()

	resp := env.do("GET", "/api/backup/database", nil, false)
	backup, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.HasPrefix(backup, []byte("SQLite format 3\x00")) {
		t.Fatalf("download: %d, %d bytes, not a SQLite file", resp.StatusCode, len(backup))
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".db") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if bytes.Contains(backup, []byte(env.csrf)) {
		t.Error("the backup holds the session's CSRF token")
	}

	// More history after the backup; a restore takes the log back to it.
	env.do("POST", "/api/hs/users", map[string]any{"name": "carol"}, true).Body.Close()

	post := func(path string, body []byte, csrf bool) *http.Response {
		req, _ := http.NewRequest("POST", env.srv.URL+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/octet-stream")
		if csrf {
			req.Header.Set("X-CSRF-Token", env.csrf)
		}
		resp, err := env.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp = post("/api/backup/restore", backup, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("restore without the CSRF token: %d, want 403", resp.StatusCode)
	}

	type info struct {
		CreatedAt  string           `json:"createdAt"`
		AppVersion string           `json:"appVersion"`
		Rows       map[string]int64 `json:"rows"`
	}
	looked := decode[struct {
		Backup info `json:"backup"`
	}](t, post("/api/backup/restore?dryRun=true", backup, true))
	if looked.Backup.CreatedAt == "" || looked.Backup.Rows["audit_log"] == 0 {
		t.Fatalf("dry run does not describe the file: %+v", looked.Backup)
	}
	actions := func() []string {
		out := decode[struct {
			Entries []store.AuditEntry `json:"entries"`
		}](t, env.do("GET", "/api/audit", nil, false))
		var a []string
		for _, e := range out.Entries {
			a = append(a, e.Action+" "+e.TargetName)
		}
		return a
	}
	if !slices.Contains(actions(), "user.create carol") {
		t.Fatalf("a dry run changed the log: %v", actions())
	}

	for name, body := range map[string][]byte{"text": []byte("not a database"), "empty": nil} {
		resp = post("/api/backup/restore", body, true)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("restoring %s: %d, want 400", name, resp.StatusCode)
		}
	}

	restored := decode[struct {
		Restored info `json:"restored"`
	}](t, post("/api/backup/restore", backup, true))
	if restored.Restored.Rows["audit_log"] != looked.Backup.Rows["audit_log"] {
		t.Errorf("restore reports %+v", restored.Restored)
	}
	after := actions()
	if slices.Contains(after, "user.create carol") || !slices.Contains(after, "user.create bob") {
		t.Errorf("the log is not the backup's: %v", after)
	}
	if after[0] != "backup.restore " {
		t.Errorf("the restore is not the newest entry: %v", after)
	}
	// Still logged in: the session was neither in the file nor replaced.
	resp = env.do("GET", "/api/meta", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("the session did not survive the restore: %d", resp.StatusCode)
	}
	// Nothing is left in the data directory.
	if left, _ := filepath.Glob(filepath.Join(env.inner.cfg.DataDir, ".backup-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// The export is a ZIP of readable files; no key secret is in it.
func TestBackupExport(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.DataDir = t.TempDir() })
	env.login()
	alice := env.fake.AddUser("alice")
	created := decode[struct {
		PreAuthKey hsclient.PreAuthKey `json:"preAuthKey"`
	}](t, env.do("POST", "/api/hs/preauthkeys", map[string]any{"user": alice.ID, "expiration": "2030-01-01T00:00:00Z"}, true))
	if len(created.PreAuthKey.Key) < 20 {
		t.Fatalf("no key was created: %+v", created.PreAuthKey)
	}
	env.do("PUT", "/api/policy", map[string]any{"policy": "{\n  // kept comment\n  \"acls\": []\n}"}, true).Body.Close()

	resp := env.do("GET", "/api/backup/export", nil, false)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("export: %d %s", resp.StatusCode, raw)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(content)
	}
	for _, want := range []string{"README.txt", "head-control.json", "headscale/users.json", "headscale/machines.json",
		"headscale/auth-keys.json", "headscale/api-keys.json", "headscale/policy.hujson", "head-control/audit-log.json",
		"head-control/key-labels.json", "head-control/rule-names.json", "head-control/registrations.json"} {
		if _, ok := files[want]; !ok {
			t.Errorf("%s is missing from the export", want)
		}
	}
	if !strings.Contains(files["headscale/users.json"], "alice") {
		t.Error("users.json does not name the user")
	}
	if !strings.Contains(files["headscale/policy.hujson"], "// kept comment") {
		t.Error("the policy lost its comment")
	}
	history := 0
	for name := range files {
		if strings.HasPrefix(name, "head-control/policy-history/") {
			history++
		}
	}
	if history == 0 {
		t.Error("no policy history in the export")
	}
	for name, content := range files {
		if strings.Contains(content, created.PreAuthKey.Key) {
			t.Errorf("%s holds the full auth key", name)
		}
		if strings.Contains(content, "hskey-api-uipfx-secret") {
			t.Errorf("%s holds Head-Control's API key", name)
		}
	}
	if strings.Contains(files["README.txt"], "Not everything could be read") {
		t.Errorf("the export reports problems: %s", files["README.txt"])
	}
}
