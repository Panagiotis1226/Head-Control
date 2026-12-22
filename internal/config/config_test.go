package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidateBcryptHash(t *testing.T) {
	// A real hash produced by golang.org/x/crypto/bcrypt (structure only —
	// not a hash of any password in use).
	valid := "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	if err := validateBcryptHash(valid); err != nil {
		t.Fatalf("valid hash rejected: %v", err)
	}

	// The exact failure mode Docker Compose interpolation produces: the hash
	// is cut off after the cost segment because "$<salt...>" was substituted
	// as an (unset) variable.
	err := validateBcryptHash("$2b$10$")
	if err == nil {
		t.Fatal("truncated hash accepted")
	}
	if !strings.Contains(err.Error(), "single quotes") {
		t.Fatalf("truncation error should explain the compose fix, got: %v", err)
	}

	if err := validateBcryptHash("not-a-hash"); err == nil {
		t.Fatal("garbage accepted as hash")
	}
}

func TestParseTrustedProxies(t *testing.T) {
	got, err := parseTrustedProxies(" 127.0.0.1, 172.18.0.5/16 ,fd00::/8,, ::ffff:10.0.0.1 ")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1/32", "172.18.0.0/16", "fd00::/8", "10.0.0.1/32"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("entry %d = %s, want %s", i, got[i], want[i])
		}
	}
	if got, err := parseTrustedProxies(""); err != nil || len(got) != 0 {
		t.Errorf("empty value: got %v, %v", got, err)
	}
	if _, err := parseTrustedProxies("127.0.0.1, proxy.local"); err == nil {
		t.Error("a hostname must be rejected")
	}
}

func TestSessionMaxLifetime(t *testing.T) {
	t.Setenv("HEADSCALE_URL", "http://headscale:8080")
	t.Setenv("HEADSCALE_API_KEY", "hskey-api-x-y")
	t.Setenv("ADMIN_PASSWORD", "a-long-enough-password")

	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionLifetime != 12*time.Hour || c.SessionMaxLifetime != 7*24*time.Hour {
		t.Fatalf("defaults: lifetime %v, max %v", c.SessionLifetime, c.SessionMaxLifetime)
	}

	t.Setenv("SESSION_LIFETIME", "48h")
	t.Setenv("SESSION_MAX_LIFETIME", "24h")
	if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "SESSION_MAX_LIFETIME") {
		t.Fatalf("a maximum shorter than the idle lifetime must be rejected, got %v", err)
	}
}

func TestAdminPasswordMinLengthIsOptIn(t *testing.T) {
	t.Setenv("HEADSCALE_URL", "http://headscale:8080")
	t.Setenv("HEADSCALE_API_KEY", "hskey-api-x-y")
	t.Setenv("ADMIN_PASSWORD", "abc")

	// Off by default: a short password for a test server just works, silently.
	c, err := FromEnv()
	if err != nil {
		t.Fatalf("a short password must be accepted by default: %v", err)
	}
	if len(c.Warnings) != 0 {
		t.Fatalf("unexpected warnings by default: %v", c.Warnings)
	}

	t.Setenv("ADMIN_PASSWORD_MIN_LENGTH", "12")
	if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "ADMIN_PASSWORD_MIN_LENGTH") {
		t.Fatalf("expected the minimum to be enforced, got %v", err)
	}
	t.Setenv("ADMIN_PASSWORD", "eleven-char")
	if _, err := FromEnv(); err == nil {
		t.Fatal("11 characters must not pass a minimum of 12")
	}
	t.Setenv("ADMIN_PASSWORD", "twelve-chars")
	if _, err := FromEnv(); err != nil {
		t.Fatalf("12 characters must pass a minimum of 12: %v", err)
	}

	// A hash hides the length: start anyway and say the check was skipped.
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("ADMIN_PASSWORD_HASH", "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")
	c, err = FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "ADMIN_PASSWORD_MIN_LENGTH") {
		t.Fatalf("expected one warning about the skipped check, got %v", c.Warnings)
	}

	t.Setenv("ADMIN_PASSWORD_MIN_LENGTH", "eight")
	if _, err := FromEnv(); err == nil {
		t.Fatal("a non-numeric minimum must be rejected")
	}
}

func TestPlainHTTPWarning(t *testing.T) {
	quiet := []string{
		"https://headscale.example.com",
		"http://headscale:8080", // Docker service name
		"http://localhost:8080",
		"http://127.0.0.1:8080",
		"http://[::1]:8080",
		"http://10.0.0.5:8080",
		"http://192.168.1.10",
		"http://172.18.0.2:8080",
		"http://100.64.0.3:8080", // tailnet address
		"http://headscale.internal:8080",
		"http://hs.lan",
		"http://hs.tailnet.ts.net",
	}
	for _, u := range quiet {
		if w := plainHTTPWarning(u); w != "" {
			t.Errorf("%s: unexpected warning %q", u, w)
		}
	}
	for _, u := range []string{"http://headscale.example.com", "http://203.0.113.10:8080", "http://[2001:db8::1]:8080"} {
		if w := plainHTTPWarning(u); w == "" {
			t.Errorf("%s: expected a warning", u)
		}
	}
}

func TestBasePathWarning(t *testing.T) {
	for _, p := range []string{"", "/head-control", "/ui", "/administration", "/x/admin"} {
		if w := basePathWarning(p); w != "" {
			t.Errorf("%q: unexpected warning %q", p, w)
		}
	}
	for _, p := range []string{"/admin", "/admin/ui"} {
		if w := basePathWarning(p); w == "" {
			t.Errorf("%q: expected a warning", p)
		}
	}
}
