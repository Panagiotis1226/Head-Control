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

// Routes are approved and revoked against the revision the browser saw: a
// node that changed in between is not overwritten, the answer is a 409 that
// carries the node as it is now.
func TestGuardedRouteMerge(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	user := env.fake.AddUser("alice")
	node := env.fake.AddNode(user, "router", "10.0.0.0/24", "192.168.1.0/24", "0.0.0.0/0", "::/0")
	// The fake changes its node in place; this is the revision "the browser saw".
	loaded := node.Revision
	type nodeOut struct {
		Node  hsclient.Node `json:"node"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}

	// Approve one route with the current revision.
	resp := env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{
		"approve": []string{"10.0.0.0/24"}, "revision": loaded,
	}, true)
	out := decode[nodeOut](t, resp)
	if len(out.Node.EnabledRoutes) != 1 || out.Node.EnabledRoutes[0] != "10.0.0.0/24" {
		t.Fatalf("unexpected enabled routes: %v", out.Node.EnabledRoutes)
	}

	// The old revision is stale now: 409 with the fresh node, nothing changed.
	resp = env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{
		"approve": []string{"192.168.1.0/24"}, "revision": loaded,
	}, true)
	stale := decode[nodeOut](t, resp)
	if resp.StatusCode != 409 || stale.Error.Code != "conflict" || stale.Node.Revision != out.Node.Revision ||
		len(stale.Node.EnabledRoutes) != 1 {
		t.Fatalf("stale revision: status %d, body %+v; want 409 conflict with the fresh node", resp.StatusCode, stale)
	}

	// With the fresh revision the merge keeps what was approved before, and
	// one exit route brings its pair.
	resp = env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{
		"approve": []string{"0.0.0.0/0"}, "revision": stale.Node.Revision,
	}, true)
	out = decode[nodeOut](t, resp)
	if got := strings.Join(out.Node.EnabledRoutes, " "); got != "0.0.0.0/0 10.0.0.0/24 ::/0" {
		t.Fatalf("after approving the exit route: %q", got)
	}
	resp = env.do("POST", "/api/hs/nodes/"+node.ID+"/routes", map[string]any{"revoke": []string{"::/0"}}, true)
	out = decode[nodeOut](t, resp)
	if got := strings.Join(out.Node.EnabledRoutes, " "); got != "10.0.0.0/24" {
		t.Fatalf("after revoking one exit route (no revision = no guard): %q", got)
	}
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

	// A policy headscale refuses comes back with its problems and where
	// they are, for the editor to mark.
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": "{\n  \"acls\": [{\"src\": [\"INVALID\"], \"dst\": [\"FAILTEST:22\"]}],\n}"}, true)
	invalid := decode[struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				PolicyErrors []struct {
					Message string `json:"message"`
					Line    *int   `json:"line"`
				} `json:"policyErrors"`
				FailedTests []struct {
					Src, Dst, Want, Got string
				} `json:"failedTests"`
			} `json:"details"`
		} `json:"error"`
	}](t, resp)
	d := invalid.Error.Details
	if resp.StatusCode != 422 || invalid.Error.Code != "policy_invalid" {
		t.Fatalf("invalid policy: status %d, code %q; want 422 policy_invalid", resp.StatusCode, invalid.Error.Code)
	}
	if len(d.PolicyErrors) != 1 || d.PolicyErrors[0].Line == nil || *d.PolicyErrors[0].Line != 2 {
		t.Fatalf("policy errors should carry the line: %+v", d.PolicyErrors)
	}
	if len(d.FailedTests) != 1 || d.FailedTests[0].Want != "accept" || d.FailedTests[0].Got != "deny" {
		t.Fatalf("failed tests should come through: %+v", d.FailedTests)
	}
	// The check endpoint answers the same way and stores nothing.
	resp = env.do("POST", "/api/policy/check", map[string]string{"policy": `{"acls":[{"src":["INVALID"]}]}`}, true)
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("check of an invalid policy: got %d, want 422", resp.StatusCode)
	}

	// History recorded the save.
	resp = env.do("GET", "/api/policy/versions", nil, false)
	hist := decode[struct {
		Versions []store.PolicyVersion `json:"versions"`
	}](t, resp)
	if len(hist.Versions) == 0 {
		t.Fatal("expected at least one policy version")
	}
}

// A fresh database-mode headscale that never had a policy set answers with
// an empty policy; the UI must see it as empty and editable.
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

// File mode: headscale says it reads a file, Head-Control writes the mounted
// file and asks headscale to read it, and a file changed by hand shows as
// pending until headscale has read it.
func TestPolicyFileMode(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.hujson")
	os.WriteFile(policyPath, []byte(`{"acls":[]}`), 0o644)

	env := newTestEnv(t, func(c *config.Config) {
		c.PolicyFilePath = policyPath
	})
	env.fake.Mu.Lock()
	env.fake.PolicyMode, env.fake.PolicyPath = "file", policyPath
	env.fake.Policy = `{"acls":[]}`
	env.fake.Mu.Unlock()
	env.login()

	// GET reports the mode headscale runs in, and the file capabilities.
	resp := env.do("GET", "/api/policy", nil, false)
	state := decode[struct {
		Mode         string `json:"mode"`
		Path         string `json:"path"`
		FileMounted  bool   `json:"fileMounted"`
		FileWritable bool   `json:"fileWritable"`
		Writable     bool   `json:"writable"`
	}](t, resp)
	if state.Mode != "file" || state.Path != policyPath || !state.FileMounted || !state.FileWritable || !state.Writable {
		t.Fatalf("file mode state wrong: %+v", state)
	}

	// Save writes the file and headscale reloads it: in force at once.
	newPolicy := `{"acls":[{"action":"accept","src":["tag:web"],"dst":["tag:db:5432"]}]}`
	resp = env.do("PUT", "/api/policy", map[string]string{"policy": newPolicy}, true)
	out := decode[struct {
		Mode          string `json:"mode"`
		Reloaded      bool   `json:"reloaded"`
		ReloadPending bool   `json:"reloadPending"`
		Warning       string `json:"warning"`
	}](t, resp)
	if out.Mode != "file" || !out.Reloaded || out.ReloadPending || out.Warning != "" {
		t.Fatalf("expected a file-mode save that is in force, got %+v", out)
	}
	onDisk, _ := os.ReadFile(policyPath)
	if string(onDisk) != newPolicy {
		t.Fatalf("policy file not updated: %s", onDisk)
	}
	// A backup of the previous content exists.
	if _, err := os.Stat(policyPath + ".bak"); err != nil {
		t.Fatalf("expected .bak: %v", err)
	}

	pending := func(path string) bool {
		t.Helper()
		return decode[struct {
			ReloadPending bool `json:"reloadPending"`
		}](t, env.do("GET", path, nil, false)).ReloadPending
	}
	if pending("/api/policy") || pending("/api/policy/model") {
		t.Fatal("nothing is pending after a save headscale reloaded")
	}

	// The file is changed by hand: pending in both editors until reloaded.
	byHand := `{"acls":[{"action":"accept","src":["tag:a"],"dst":["tag:b:22"]}]}`
	os.WriteFile(policyPath, []byte(byHand), 0o644)
	if !pending("/api/policy") || !pending("/api/policy/model") {
		t.Fatal("a file headscale has not read must show as pending")
	}

	// Reloading needs CSRF, makes headscale read the file and clears it.
	resp = env.do("POST", "/api/policy/reload", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("reload without CSRF: got %d, want 403", resp.StatusCode)
	}
	resp = env.do("POST", "/api/policy/reload", nil, true)
	reloaded := decode[struct {
		Policy        string `json:"policy"`
		ReloadPending bool   `json:"reloadPending"`
	}](t, resp)
	if resp.StatusCode != 200 || reloaded.Policy != byHand || reloaded.ReloadPending {
		t.Fatalf("reload: status %d, %+v", resp.StatusCode, reloaded)
	}

	// A file headscale refuses: the reload says why, the old policy stays.
	os.WriteFile(policyPath, []byte("{\n  \"acls\": [\n"), 0o644)
	resp = env.do("POST", "/api/policy/reload", nil, true)
	refused := decode[struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}](t, resp)
	if resp.StatusCode != 422 || refused.Error.Code != "policy_invalid" {
		t.Fatalf("reload of a broken file: status %d, code %q", resp.StatusCode, refused.Error.Code)
	}
	if !pending("/api/policy") {
		t.Fatal("a refused file stays pending")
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

// Revoking the API key Head-Control itself uses would cut the UI off. The
// key is recognised by the ID headscale reports for it, not by its prefix.
func TestSelfLockoutGuard(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	own := env.fake.OwnKey().ID
	type keyList struct {
		APIKeys    []hsclient.APIKey `json:"apiKeys"`
		UIAPIKeyID string            `json:"uiApiKeyId"`
	}
	type errOut struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}

	list := decode[keyList](t, env.do("GET", "/api/hs/apikeys", nil, false))
	if list.UIAPIKeyID != own || len(list.APIKeys) != 1 || list.APIKeys[0].State != "valid" {
		t.Fatalf("the list must name the key in use: %+v", list)
	}

	resp := env.do("DELETE", "/api/hs/apikeys/"+own, nil, true)
	guard := decode[errOut](t, resp)
	if resp.StatusCode != 409 || guard.Error.Code != "self_lockout" {
		t.Fatalf("expected the self-lockout guard, got %d %+v", resp.StatusCode, guard)
	}
	env.fake.Mu.Lock()
	revoked := env.fake.OwnKey().Revoked != nil
	env.fake.Mu.Unlock()
	if revoked {
		t.Fatal("the UI's own key was revoked despite the guard")
	}

	// Another key is revoked without ceremony, and stays listed as revoked.
	created := decode[struct {
		APIKey hsclient.APIKey `json:"apiKey"`
	}](t, env.do("POST", "/api/hs/apikeys", map[string]any{}, true))
	if created.APIKey.Key == "" || created.APIKey.Expiry == nil {
		t.Fatalf("a new key must come with its secret and an expiry: %+v", created.APIKey)
	}
	resp = env.do("DELETE", "/api/hs/apikeys/"+created.APIKey.ID, nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("revoking another key: got %d", resp.StatusCode)
	}
	list = decode[keyList](t, env.do("GET", "/api/hs/apikeys", nil, false))
	if len(list.APIKeys) != 2 || list.APIKeys[1].State != "revoked" || list.APIKeys[1].Key != "" {
		t.Fatalf("a revoked key stays listed, without a secret: %+v", list.APIKeys)
	}

	// With the confirmation the own key goes, and headscale then refuses it.
	resp = env.do("DELETE", "/api/hs/apikeys/"+own+"?confirmSelfLockout=true", nil, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 with confirmation, got %d: %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	resp = env.do("GET", "/api/hs/users", nil, false)
	locked := decode[errOut](t, resp)
	if resp.StatusCode != 502 || locked.Error.Code != "headscale_unauthenticated" {
		t.Fatalf("after revoking its own key: status %d, code %q; headscale's 401 must not look like an expired UI session", resp.StatusCode, locked.Error.Code)
	}
}

func TestAuthKeyCreateReturnsSecretOnceAndAuditsWithoutIt(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	user := env.fake.AddUser("alice")
	type keyList struct {
		AuthKeys []hsclient.AuthKey `json:"authKeys"`
	}

	resp := env.do("POST", "/api/hs/authkeys", map[string]any{
		"userId": user.ID, "reusable": true, "description": "build farm",
	}, true)
	out := decode[struct {
		AuthKey hsclient.AuthKey `json:"authKey"`
	}](t, resp)
	if out.AuthKey.Key == "" {
		t.Fatal("create must return the full secret")
	}
	// Headscale requires an expiry; without one sent, a short default is used.
	if out.AuthKey.Expiry == nil || time.Until(*out.AuthKey.Expiry) > 2*time.Hour {
		t.Fatalf("expected a default expiry of about an hour, got %v", out.AuthKey.Expiry)
	}
	if out.AuthKey.Description != "build farm" || out.AuthKey.Owner.User == nil || out.AuthKey.Owner.User.Name != "alice" {
		t.Fatalf("unexpected key: %+v", out.AuthKey)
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
		if bytes.Contains(blob, []byte(out.AuthKey.Key)) {
			t.Fatalf("audit entry leaks the key secret: %s", blob)
		}
	}

	// The list never carries the secret.
	listed := decode[keyList](t, env.do("GET", "/api/hs/authkeys", nil, false))
	if len(listed.AuthKeys) != 1 || listed.AuthKeys[0].Key != "" || listed.AuthKeys[0].State != "valid" {
		t.Fatalf("listed keys: %+v", listed.AuthKeys)
	}

	// Revoking keeps the record, marked revoked.
	resp = env.do("DELETE", "/api/hs/authkeys/"+out.AuthKey.ID, nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("revoke: got %d", resp.StatusCode)
	}
	listed = decode[keyList](t, env.do("GET", "/api/hs/authkeys", nil, false))
	if len(listed.AuthKeys) != 1 || listed.AuthKeys[0].State != "revoked" {
		t.Fatalf("after revoking: %+v", listed.AuthKeys)
	}

	// A key is for a user or for tags, never both and never neither; a tag
	// must be one the policy knows.
	for name, body := range map[string]map[string]any{
		"both":    {"userId": user.ID, "tags": []string{"tag:ci"}},
		"neither": {"reusable": true},
	} {
		resp = env.do("POST", "/api/hs/authkeys", body, true)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("%s: got %d, want 400", name, resp.StatusCode)
		}
	}
	resp = env.do("POST", "/api/hs/authkeys", map[string]any{"tags": []string{"tag:ci"}}, true)
	refused := decode[struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Tags []string `json:"tags"`
			} `json:"details"`
		} `json:"error"`
	}](t, resp)
	if resp.StatusCode != 422 || refused.Error.Code != "tags_not_permitted" || len(refused.Error.Details.Tags) != 1 {
		t.Fatalf("a tag the policy does not define: status %d, %+v", resp.StatusCode, refused)
	}
}

func TestOAuthClientCreateReturnsSecretOnceAndAuditsWithoutIt(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	env.fake.Policy = `{"tagOwners": {"tag:ci": ["autogroup:member"]}}`
	type clientList struct {
		OAuthClients []hsclient.OAuthClient `json:"oauthClients"`
		Scopes       []string               `json:"scopes"`
	}
	type refusal struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Scopes []string `json:"scopes"`
				Tags   []string `json:"tags"`
			} `json:"details"`
		} `json:"error"`
	}

	// The list comes with the scopes headscale knows, for the form.
	listed := decode[clientList](t, env.do("GET", "/api/hs/oauthclients", nil, false))
	if len(listed.OAuthClients) != 0 || len(listed.Scopes) != len(hsclient.Scopes) {
		t.Fatalf("empty list: %+v", listed)
	}

	// Writes need the CSRF token.
	resp := env.do("POST", "/api/hs/oauthclients", map[string]any{"scopes": []string{"all:read"}}, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("create without CSRF token: got %d, want 403", resp.StatusCode)
	}

	resp = env.do("POST", "/api/hs/oauthclients", map[string]any{
		"description": "ci joiner", "scopes": []string{"devices:core", "auth_keys"}, "tags": []string{"tag:ci"},
	}, true)
	out := decode[struct {
		OAuthClient hsclient.OAuthClient `json:"oauthClient"`
	}](t, resp)
	c := out.OAuthClient
	if !strings.HasPrefix(c.Key, "hskey-client-"+c.ID+"-") {
		t.Fatalf("create must return the secret, with the client ID in it: %+v", c)
	}
	if c.Description != "ci joiner" || len(c.Scopes) != 2 || len(c.Tags) != 1 || c.State != "valid" {
		t.Fatalf("unexpected client: %+v", c)
	}

	// The list never carries the secret.
	listed = decode[clientList](t, env.do("GET", "/api/hs/oauthclients", nil, false))
	if len(listed.OAuthClients) != 1 || listed.OAuthClients[0].Key != "" || listed.OAuthClients[0].ID != c.ID {
		t.Fatalf("listed clients: %+v", listed.OAuthClients)
	}

	// What headscale refuses arrives with its code and the offenders.
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   string
		scopes int
		tags   int
	}{
		"no scopes":        {map[string]any{"scopes": []string{}}, 400, "bad_request", 0, 0},
		"long description": {map[string]any{"scopes": []string{"all:read"}, "description": strings.Repeat("x", 51)}, 400, "bad_request", 0, 0},
		"unknown scope":    {map[string]any{"scopes": []string{"all:read", "nonsense"}}, 422, "invalid_scope", 1, 0},
		"needs tags":       {map[string]any{"scopes": []string{"devices:core"}}, 422, "scope_requires_tags", 1, 0},
		"unknown tag":      {map[string]any{"scopes": []string{"devices:core"}, "tags": []string{"tag:nope"}}, 422, "tags_not_permitted", 0, 1},
	} {
		resp = env.do("POST", "/api/hs/oauthclients", tc.body, true)
		got := decode[refusal](t, resp)
		if resp.StatusCode != tc.status || got.Error.Code != tc.code ||
			len(got.Error.Details.Scopes) != tc.scopes || len(got.Error.Details.Tags) != tc.tags {
			t.Errorf("%s: status %d, %+v", name, resp.StatusCode, got)
		}
	}

	// Revoking keeps the record, marked revoked, and can be repeated.
	for range 2 {
		resp = env.do("DELETE", "/api/hs/oauthclients/"+c.ID, nil, true)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("revoke: got %d", resp.StatusCode)
		}
	}
	listed = decode[clientList](t, env.do("GET", "/api/hs/oauthclients", nil, false))
	if len(listed.OAuthClients) != 1 || listed.OAuthClients[0].State != "revoked" || listed.OAuthClients[0].Revoked == nil {
		t.Fatalf("after revoking: %+v", listed.OAuthClients)
	}
	resp = env.do("DELETE", "/api/hs/oauthclients/ffffffffffff", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("revoking an unknown client: got %d, want 404", resp.StatusCode)
	}

	// The audit trail names the client and what it may do, never the secret.
	audit := decode[struct {
		Entries []store.AuditEntry `json:"entries"`
	}](t, env.do("GET", "/api/audit", nil, false))
	var created, revoked bool
	for _, e := range audit.Entries {
		blob, _ := json.Marshal(e)
		if bytes.Contains(blob, []byte(c.Key)) || bytes.Contains(blob, []byte(strings.TrimPrefix(c.Key, "hskey-client-"+c.ID+"-"))) {
			t.Fatalf("audit entry leaks the client secret: %s", blob)
		}
		if e.Action == "oauthclient.create" && e.TargetID == c.ID && e.Outcome != "error" {
			created = true
			if want := "headscale api oauth-clients create devices:core,auth_keys --tags tag:ci -d 'ci joiner'"; e.CLI != want {
				t.Errorf("create CLI line: got %q, want %q", e.CLI, want)
			}
		}
		if e.Action == "oauthclient.revoke" && e.TargetID == c.ID && e.TargetName == "ci joiner" {
			revoked = true
		}
	}
	if !created || !revoked {
		t.Fatalf("audit entries for create and revoke: created=%t revoked=%t", created, revoked)
	}
}

func TestUpdateClient(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	ready := env.fake.AddNode(alice, "ready")
	closed := env.fake.AddNode(alice, "closed")
	away := env.fake.AddNode(alice, "away")
	env.fake.Mu.Lock()
	for _, n := range []*hsclient.Node{ready, closed, away} {
		n.UpdateAvailable = true
		n.ConnectedToControl = n != away
	}
	env.fake.RemoteUpdates = map[string]bool{ready.ID: true, away.ID: true}
	env.fake.Mu.Unlock()

	type refusal struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}

	// A machine that takes the update: headscale answers with the node.
	resp := env.do("POST", "/api/hs/nodes/"+ready.ID+"/update-client", nil, true)
	out := decode[struct {
		Node hsclient.Node `json:"node"`
	}](t, resp)
	if resp.StatusCode != 200 || out.Node.ID != ready.ID || out.Node.UpdateAvailable {
		t.Fatalf("update started: status %d, %+v", resp.StatusCode, out.Node)
	}

	// A refusal arrives with headscale's reason, not as "the machine changed".
	for id, reason := range map[string]string{closed.ID: "updatesNotAllowed", away.ID: "notConnected"} {
		resp = env.do("POST", "/api/hs/nodes/"+id+"/update-client", nil, true)
		got := decode[refusal](t, resp)
		if resp.StatusCode != 409 || got.Error.Code != "update_refused" || got.Error.Details.Reason != reason {
			t.Errorf("node %s: status %d, %+v; want update_refused/%s", id, resp.StatusCode, got, reason)
		}
	}
	resp = env.do("POST", "/api/hs/nodes/9999/update-client", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unknown node: got %d, want 404", resp.StatusCode)
	}
	resp = env.do("POST", "/api/hs/nodes/"+ready.ID+"/update-client", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("without CSRF token: got %d, want 403", resp.StatusCode)
	}

	audit := decode[struct {
		Entries []store.AuditEntry `json:"entries"`
	}](t, env.do("GET", "/api/audit", nil, false))
	var started, refused bool
	for _, e := range audit.Entries {
		if e.Action != "node.update-client" {
			continue
		}
		if e.TargetID == ready.ID && e.Outcome != "error" && e.CLI == "headscale nodes update-client "+ready.ID {
			started = true
		}
		if e.TargetID == closed.ID && e.Outcome == "error" && e.Error == "update refused: updatesNotAllowed" && e.TargetName == "closed" {
			refused = true
		}
	}
	if !started || !refused {
		t.Fatalf("audit entries: started=%t refused=%t: %+v", started, refused, audit.Entries)
	}

	// The oldest client headscale lets in is part of /api/meta.
	meta := decode[struct {
		MinClientVersion string `json:"minClientVersion"`
	}](t, env.do("GET", "/api/meta", nil, false))
	if meta.MinClientVersion != config.MinTailscaleClient {
		t.Fatalf("minClientVersion: got %q", meta.MinClientVersion)
	}
}

func TestTagsOverview(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	env.fake.Policy = `{"tagOwners": {"tag:ci": ["autogroup:member"]}}`
	alice := env.fake.AddUser("alice")
	web := env.fake.AddNode(alice, "web-1")
	env.fake.Mu.Lock()
	web.Owner = hsclient.Owner{Tags: []string{"tag:web"}}
	env.fake.Mu.Unlock()

	out := decode[struct {
		Tags []hsclient.Tag `json:"tags"`
	}](t, env.do("GET", "/api/hs/tags", nil, false))
	got := map[string]hsclient.Tag{}
	for _, tag := range out.Tags {
		got[tag.Tag] = tag
	}
	// A tag the policy defines but no machine has, and one a machine has
	// that the policy does not define.
	if ci, ok := got["tag:ci"]; !ok || !ci.InPolicy || ci.NodeCount != 0 {
		t.Errorf("tag:ci: %+v (present %t)", ci, ok)
	}
	if w, ok := got["tag:web"]; !ok || w.InPolicy || w.NodeCount != 1 || len(w.Nodes) != 1 || w.Nodes[0].Name != "web-1" {
		t.Errorf("tag:web: %+v (present %t)", w, ok)
	}
}

func TestAPIKeyOwnerAndFirstSeen(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	type keyList struct {
		APIKeys []hsclient.APIKey `json:"apiKeys"`
		Since   *time.Time        `json:"onHeadscale030Since"`
	}

	// The first list records when headscale 0.30 was first reached; later
	// lists, of either kind of key, report the same time.
	before := time.Now().Add(-2 * time.Second)
	first := decode[keyList](t, env.do("GET", "/api/hs/apikeys", nil, false))
	if first.Since == nil || first.Since.Before(before) || first.Since.After(time.Now().Add(time.Second)) {
		t.Fatalf("onHeadscale030Since: %v", first.Since)
	}
	again := decode[keyList](t, env.do("GET", "/api/hs/authkeys", nil, false))
	if again.Since == nil || !again.Since.Equal(*first.Since) {
		t.Fatalf("the time moved: %v then %v", first.Since, again.Since)
	}

	// A key with an owner: headscale records the user, the history names it.
	resp := env.do("POST", "/api/hs/apikeys", map[string]any{"userId": alice.ID}, true)
	created := decode[struct {
		APIKey hsclient.APIKey `json:"apiKey"`
	}](t, resp)
	if resp.StatusCode != 200 || created.APIKey.Owner == nil || created.APIKey.Owner.User == nil || created.APIKey.Owner.User.Name != "alice" {
		t.Fatalf("key with owner: status %d, %+v", resp.StatusCode, created.APIKey)
	}
	audit := decode[struct {
		Entries []store.AuditEntry `json:"entries"`
	}](t, env.do("GET", "/api/audit", nil, false))
	found := false
	for _, e := range audit.Entries {
		if e.Action == "apikey.create" && e.TargetID == created.APIKey.ID {
			found = strings.HasSuffix(e.CLI, " --user alice") && strings.HasSuffix(e.Summary, ", owner alice")
		}
	}
	if !found {
		t.Fatalf("audit entry for the owned key: %+v", audit.Entries)
	}

	// An owner headscale does not know is its refusal, not a key without one.
	resp = env.do("POST", "/api/hs/apikeys", map[string]any{"userId": "9999"}, true)
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Fatal("a key for an unknown user was created")
	}
}

func TestHeadscaleConfigPassesThrough(t *testing.T) {
	env := newTestEnv(t, nil)

	resp := env.do("GET", "/api/hs/config", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("before login: got %d, want 401", resp.StatusCode)
	}

	env.login()
	env.fake.Mu.Lock()
	env.fake.Config = "# Where the policy is kept.\npolicy:\n\n  # One of: `file`, `database`.\n  mode: database\noidc:\n  client_secret: <redacted>\n"
	want := env.fake.Config
	env.fake.Mu.Unlock()
	out := decode[struct {
		YAML string `json:"yaml"`
	}](t, env.do("GET", "/api/hs/config", nil, false))
	if out.YAML != want {
		t.Fatalf("config: got %q, want %q", out.YAML, want)
	}
}

func TestDeviceDetailsFromTailscaleAPI(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	bob := env.fake.AddUser("bob")
	laptop := env.fake.AddNode(alice, "laptop")
	plain := env.fake.AddNode(alice, "plain")
	on, seen := true, time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	env.fake.Mu.Lock()
	laptop.ConnectedToControl, plain.LastSeen = true, &seen
	env.fake.Devices = map[string]hsclient.Device{laptop.ID: {
		SSHEnabled: &on,
		Distro:     &hsclient.Distro{Name: "ubuntu", Version: "26.04", CodeName: "resolute"},
		ClientConnectivity: &hsclient.ClientConnectivity{
			Endpoints: []string{"203.0.113.7:41641"},
			Latency:   map[string]hsclient.DERPLatency{"Frankfurt": {LatencyMs: 12.5, Preferred: true}, "Paris": {LatencyMs: 20}},
		},
	}}
	env.fake.Updating = map[string]bool{laptop.ID: true}
	env.fake.Mu.Unlock()

	listed := decode[struct {
		Devices []hsclient.Device `json:"devices"`
	}](t, env.do("GET", "/api/hs/devices", nil, false))
	byID := map[string]hsclient.Device{}
	for _, d := range listed.Devices {
		byID[d.ID] = d
	}
	if d := byID[laptop.ID]; d.SSHEnabled == nil || !*d.SSHEnabled || d.Distro.Name != "ubuntu" || len(d.ClientConnectivity.Endpoints) != 1 {
		t.Errorf("laptop: %+v", d)
	}
	if d := byID[plain.ID]; d.SSHEnabled == nil || *d.SSHEnabled || len(d.ClientConnectivity.Endpoints) != 0 {
		t.Errorf("a machine that reports nothing: %+v", d)
	}

	detail := decode[struct {
		Device       hsclient.Device `json:"device"`
		UpdateStatus string          `json:"updateStatus"`
	}](t, env.do("GET", "/api/hs/nodes/"+laptop.ID+"/details", nil, false))
	if detail.Device.ID != laptop.ID || !detail.Device.ClientConnectivity.Latency["Frankfurt"].Preferred || detail.UpdateStatus != "updating" {
		t.Errorf("details: %+v", detail)
	}
	resp := env.do("GET", "/api/hs/nodes/9999/details", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("details of an unknown machine: got %d, want 404", resp.StatusCode)
	}

	activity := decode[struct {
		Users []hsclient.TailnetUser `json:"users"`
	}](t, env.do("GET", "/api/hs/users/activity", nil, false))
	got := map[string]hsclient.TailnetUser{}
	for _, u := range activity.Users {
		got[u.ID] = u
	}
	if a := got[alice.ID]; !a.CurrentlyConnected || a.DeviceCount != 2 || a.LastSeen == nil {
		t.Errorf("alice: %+v", a)
	}
	// A user without machines was never seen: no time rather than year 1.
	if b := got[bob.ID]; b.CurrentlyConnected || b.DeviceCount != 0 || b.LastSeen != nil {
		t.Errorf("bob: %+v", b)
	}

	resp = env.do("GET", "/api/hs/devices", nil, false)
	resp.Body.Close()
	env2 := newTestEnv(t, nil)
	resp = env2.do("GET", "/api/hs/devices", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("before login: got %d, want 401", resp.StatusCode)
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
	alice := env.fake.AddUser("alice")
	const authID = "hskey-authreq-0123456789abcdef01234567"
	env.fake.AddAuthRequest(authID, "Laptop", "10.1.0.0/24")

	// Looking the code up says what waits, before anything is decided. A
	// full registration URL is accepted and the auth ID extracted.
	looked := decode[struct {
		Request hsclient.AuthRequest `json:"request"`
	}](t, env.do("POST", "/api/hs/auth/lookup", map[string]any{"authId": "https://hs.example.com/register/" + authID}, true))
	if looked.Request.Kind != "registration" || looked.Request.Hostname != "Laptop" {
		t.Fatalf("lookup: %+v", looked.Request)
	}

	// A registration is not approved; it is registered to a user.
	resp := env.do("POST", "/api/hs/auth/approve", map[string]any{"authId": authID}, true)
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("approving a registration: got %d, want 409", resp.StatusCode)
	}

	resp = env.do("POST", "/api/hs/register", map[string]any{
		"userId": alice.ID, "authId": "https://hs.example.com/register/" + authID,
	}, true)
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("register failed: %d %s", resp.StatusCode, body)
	}
	reg := decode[struct {
		Node hsclient.Node `json:"node"`
	}](t, resp)
	if reg.Node.Hostname != "Laptop" || reg.Node.Owner.User == nil || reg.Node.Owner.User.ID != alice.ID {
		t.Fatalf("registered node: %+v", reg.Node)
	}

	// The handoff history recorded both, with the user's name and without
	// the full auth ID.
	resp = env.do("GET", "/api/handoffs", nil, false)
	out := decode[struct {
		Handoffs []store.Handoff `json:"handoffs"`
	}](t, resp)
	if len(out.Handoffs) != 2 {
		t.Fatalf("unexpected handoffs: %+v", out.Handoffs)
	}
	last := out.Handoffs[0]
	if last.AuthID != shortAuthID(authID) || strings.Contains(last.AuthID, "abcdef") || last.Status != "ok" || last.UserName != "alice" {
		t.Fatalf("unexpected handoff: %+v", last)
	}

	// An answered request is gone.
	resp = env.do("POST", "/api/hs/auth/lookup", map[string]any{"authId": authID}, true)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("lookup of an answered request: got %d, want 404", resp.StatusCode)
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

	// Headscale's own check rejects → 422 policy_invalid, nothing written.
	resp = env.do("PUT", "/api/policy/model", map[string]any{
		"baseHash": m.Hash,
		"rules":    []map[string]any{{"action": "accept", "src": []string{"INVALID"}, "dst": []string{"*:*"}, "enabled": true}},
	}, true)
	if resp.StatusCode != 422 {
		t.Fatalf("expected 422 from headscale check, got %d", resp.StatusCode)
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
	if resp.StatusCode != 422 {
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
// The DNS settings come from headscale's own GET /config; nothing has to be
// mounted to see them.
func TestDNSConfigView(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Config = `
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
	env.fake.Mu.Unlock()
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

// A registration auth ID authorises registering a device, and a failed
// attempt can leave it valid. Whatever goes wrong, only its shortened form
// may be stored or answered — also when headscale is unreachable, where the
// transport error would name the whole request URL.
func TestAuthIDNeverKeptInFull(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	const authID = "hskey-authreq-ABCDEFsecretsecretsecret0123456789"
	const secretPart = "secretsecretsecret"
	env.fake.Close() // headscale is gone

	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/hs/auth/lookup", map[string]any{"authId": authID}},
		{"/api/hs/auth/approve", map[string]any{"authId": authID}},
		{"/api/hs/auth/reject", map[string]any{"authId": "https://hs.example.com/register/" + authID}},
		{"/api/hs/register", map[string]any{"authId": authID, "userId": "1"}},
		{"/api/hs/debug/node", map[string]any{"authId": authID, "hostname": "box"}},
	} {
		resp := env.do("POST", c.path, c.body, true)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 500 {
			t.Fatalf("%s: got %d, want an upstream failure: %s", c.path, resp.StatusCode, body)
		}
		if strings.Contains(string(body), secretPart) {
			t.Errorf("%s answered with the full auth ID: %s", c.path, body)
		}
	}

	for _, path := range []string{"/api/handoffs", "/api/audit"} {
		resp := env.do("GET", path, nil, false)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(body), secretPart) {
			t.Errorf("%s holds the full auth ID: %s", path, body)
		}
		if !strings.Contains(string(body), "hskey-authreq-ABCDEF…") {
			t.Errorf("%s does not name the shortened auth ID: %s", path, body)
		}
	}
}

// What is pasted as a code is not checked before it is sent, so the part of
// it that the "CLI equivalent" shows is quoted like every other value.
func TestAuthIDQuotedInCLI(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	for _, id := range []string{";id;#aaaaaaaaaaaaaaaa", "$(id)aaaaaaaaaaaaaaaa", "\nid\naaaaaaaaaaaaaaaaaa"} {
		for _, path := range []string{"/api/hs/auth/approve", "/api/hs/auth/reject"} {
			env.do("POST", path, map[string]any{"authId": id}, true).Body.Close()
		}
		env.do("POST", "/api/hs/register", map[string]any{"authId": id, "userId": "1"}, true).Body.Close()
	}
	out := decode[struct {
		Entries []store.AuditEntry `json:"entries"`
	}](t, env.do("GET", "/api/audit", nil, false))
	seen := 0
	for _, e := range out.Entries {
		if !strings.HasPrefix(e.Action, "auth.") || e.Action == "auth.login" {
			continue
		}
		seen++
		// After "headscale auth <kind> " comes one quoted word.
		rest := strings.SplitN(e.CLI, " ", 4)
		if len(rest) < 4 || !strings.HasPrefix(rest[3], "'") {
			t.Errorf("auth ID not quoted in %q", e.CLI)
		}
	}
	if seen != 9 {
		t.Fatalf("expected 9 audited decisions, saw %d", seen)
	}
}

// Nothing the API answers may be cached: not a list, not an error, not the
// answer that shows a new secret once.
func TestAPIAnswersAreNotCached(t *testing.T) {
	env := newTestEnv(t, nil)
	check := func(what string, resp *http.Response) {
		t.Helper()
		resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", what, got)
		}
	}
	check("unauthenticated", env.do("GET", "/api/hs/nodes", nil, false))
	check("session", env.do("GET", "/api/auth/session", nil, false))
	check("wrong method", env.do("DELETE", "/api/auth/session", nil, false))
	env.login()
	check("list", env.do("GET", "/api/hs/nodes", nil, false))
	check("new key", env.do("POST", "/api/hs/apikeys", map[string]any{}, true))

	// The app itself is not an API answer.
	resp := env.do("GET", "/", nil, false)
	resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got == "no-store" {
		t.Errorf("the app page is marked no-store")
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
		AuthKey hsclient.AuthKey `json:"authKey"`
	}](t, env.do("POST", "/api/hs/authkeys", map[string]any{"userId": alice.ID, "expiry": "2030-01-01T00:00:00Z"}, true))
	if len(created.AuthKey.Key) < 20 {
		t.Fatalf("no key was created: %+v", created.AuthKey)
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
		"headscale/auth-keys.json", "headscale/api-keys.json", "headscale/oauth-clients.json", "headscale/tags.json",
		"headscale/config.yaml", "headscale/policy.hujson", "head-control/audit-log.json",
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
		if strings.Contains(content, created.AuthKey.Key) {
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
