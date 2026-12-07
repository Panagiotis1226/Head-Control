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
