// Package config reads Head-Control's configuration from environment
// variables and derives the capability set that drives progressive feature
// disclosure in the UI (policy file editing, DNS records).
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Supported headscale range for the runtime compatibility banner. This
// branch speaks headscale's API v0, which 0.30 introduced; headscale 0.29
// needs Head-Control 0.2.x.
const (
	MinHeadscaleMinor = 30
	MaxHeadscaleMinor = 30
)

// MinTailscaleClient is the oldest Tailscale client headscale 0.30 lets
// connect (capability version 123). An older client stays listed but cannot
// reach the server, so it cannot be updated from here either.
const MinTailscaleClient = "1.86"

// Config is the process configuration.
type Config struct {
	// Required.
	HeadscaleURL string
	APIKey       string
	// Exactly one of these two is required.
	AdminPassword     string
	AdminPasswordHash string // bcrypt

	ListenAddr      string
	BasePath        string // normalized: "" for root, else "/sub/path" (no trailing slash)
	DataDir         string
	CookieSecure    bool
	SessionLifetime time.Duration // sliding: extended while the session is used
	// SessionMaxLifetime ends a session this long after login no matter how
	// active it is.
	SessionMaxLifetime time.Duration
	// TrustedProxies lists the reverse proxies whose X-Forwarded-For header
	// is believed when working out a client's address. Empty = never.
	TrustedProxies []netip.Prefix

	// PolicyFilePath is headscale's policy file as mounted into this
	// process, for headscale servers that run with policy.mode: file.
	PolicyFilePath   string
	ExtraRecordsPath string

	CAFile         string
	HealthInterval time.Duration
	LogLevel       string
	LogFormat      string
	// PublicServerURL is the client-facing headscale URL used in copyable
	// `tailscale up` commands (may differ from HeadscaleURL behind proxies).
	PublicServerURL string

	// AdminPasswordMinLength, when > 0, refuses to start with a plaintext
	// ADMIN_PASSWORD shorter than this. Off by default.
	AdminPasswordMinLength int
	// Warnings are non-fatal findings about the configuration, logged at start.
	Warnings []string
}

// FromEnv loads and validates configuration.
func FromEnv() (*Config, error) {
	c := &Config{
		HeadscaleURL:      strings.TrimSpace(os.Getenv("HEADSCALE_URL")),
		AdminPassword:     os.Getenv("ADMIN_PASSWORD"),
		AdminPasswordHash: os.Getenv("ADMIN_PASSWORD_HASH"),
		ListenAddr:        envDefault("LISTEN_ADDR", ":8000"),
		DataDir:           envDefault("DATA_DIR", "/data"),
		PolicyFilePath:    os.Getenv("POLICY_FILE_PATH"),
		ExtraRecordsPath:  os.Getenv("EXTRA_RECORDS_PATH"),
		CAFile:            os.Getenv("HEADSCALE_CA_FILE"),
		LogLevel:          envDefault("LOG_LEVEL", "info"),
		LogFormat:         envDefault("LOG_FORMAT", "text"),
		PublicServerURL:   os.Getenv("PUBLIC_SERVER_URL"),
	}

	var err error
	if c.APIKey, err = envOrFile("HEADSCALE_API_KEY"); err != nil {
		return nil, err
	}
	if c.AdminPassword == "" {
		if c.AdminPassword, err = envFileOnly("ADMIN_PASSWORD_FILE"); err != nil {
			return nil, err
		}
	}

	if c.HeadscaleURL == "" {
		return nil, fmt.Errorf("HEADSCALE_URL is required (e.g. https://headscale.example.com)")
	}
	if c.APIKey == "" {
		return nil, fmt.Errorf("HEADSCALE_API_KEY (or HEADSCALE_API_KEY_FILE) is required — create one with `headscale api keys create`")
	}
	if c.AdminPassword == "" && c.AdminPasswordHash == "" {
		return nil, fmt.Errorf("ADMIN_PASSWORD or ADMIN_PASSWORD_HASH is required (generate a hash with the hash-password subcommand)")
	}
	if c.AdminPasswordHash != "" {
		if err := validateBcryptHash(c.AdminPasswordHash); err != nil {
			return nil, err
		}
	}
	if c.AdminPasswordMinLength, err = envInt("ADMIN_PASSWORD_MIN_LENGTH", 0); err != nil {
		return nil, err
	}
	if n := c.AdminPasswordMinLength; n > 0 {
		switch {
		case c.AdminPasswordHash != "":
			// A hash does not reveal the password's length; nothing to check.
			c.Warnings = append(c.Warnings, "ADMIN_PASSWORD_MIN_LENGTH cannot be checked against ADMIN_PASSWORD_HASH and was ignored")
		case utf8.RuneCountInString(c.AdminPassword) < n:
			return nil, fmt.Errorf("ADMIN_PASSWORD is shorter than ADMIN_PASSWORD_MIN_LENGTH (%d characters)", n)
		}
	}
	if w := plainHTTPWarning(c.HeadscaleURL); w != "" {
		c.Warnings = append(c.Warnings, w)
	}

	// Headscale 0.30 takes the format of the extra-records file from its
	// extension and refuses any other.
	if p := c.ExtraRecordsPath; p != "" {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".json", ".hujson", ".yaml", ".yml":
		default:
			c.Warnings = append(c.Warnings, "EXTRA_RECORDS_PATH ("+p+") does not end in .json, .hujson, .yaml or .yml: headscale 0.30 does not read such a file, and Head-Control will not write it. Rename the file and update dns.extra_records_path")
		}
	}

	// Settings that headscale 0.30 made unnecessary. They are accepted so an
	// upgraded deployment still starts, and reported so they get removed.
	for _, old := range []struct{ name, why string }{
		{"POLICY_MODE", "headscale 0.30 reports its policy mode"},
		{"HEADSCALE_CONFIG_PATH", "the configuration is read through headscale's API"},
		{"DOCKER_SOCK", "the policy is reloaded through headscale's API; the Docker socket is no longer used and can be unmounted"},
		{"DOCKER_CONTAINER_LABEL", "the Docker integration was removed"},
		{"DOCKER_CONTAINER_NAME", "the Docker integration was removed"},
	} {
		if os.Getenv(old.name) != "" {
			c.Warnings = append(c.Warnings, old.name+" is set but no longer used: "+old.why)
		}
	}

	if c.BasePath, err = normalizeBasePath(os.Getenv("BASE_PATH")); err != nil {
		return nil, err
	}
	if w := basePathWarning(c.BasePath); w != "" {
		c.Warnings = append(c.Warnings, w)
	}
	if c.CookieSecure, err = envBool("COOKIE_SECURE", true); err != nil {
		return nil, err
	}
	if c.SessionLifetime, err = envDuration("SESSION_LIFETIME", 12*time.Hour); err != nil {
		return nil, err
	}
	if c.SessionMaxLifetime, err = envDuration("SESSION_MAX_LIFETIME", 7*24*time.Hour); err != nil {
		return nil, err
	}
	if c.SessionMaxLifetime < c.SessionLifetime {
		return nil, fmt.Errorf("SESSION_MAX_LIFETIME (%s) must not be shorter than SESSION_LIFETIME (%s)",
			c.SessionMaxLifetime, c.SessionLifetime)
	}
	if c.TrustedProxies, err = parseTrustedProxies(os.Getenv("TRUSTED_PROXIES")); err != nil {
		return nil, err
	}
	if c.HealthInterval, err = envDuration("HEALTH_INTERVAL", 30*time.Second); err != nil {
		return nil, err
	}
	if c.PublicServerURL == "" {
		c.PublicServerURL = c.HeadscaleURL
	}
	return c, nil
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false (got %q)", key, v)
	}
	return b, nil
}

func envInt(key string, def int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a whole number, 0 or more (got %q)", key, v)
	}
	return n, nil
}

// privateNameSuffixes are DNS suffixes that never leave a private network.
var privateNameSuffixes = []string{".local", ".localhost", ".internal", ".lan", ".home.arpa", ".test", ".ts.net"}

// cgnat is the range tailnets (Tailscale/headscale) hand out addresses from.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// plainHTTPWarning returns a warning when HEADSCALE_URL is plain http to a
// host that looks like it is reached over a public network, where the API
// key would travel unencrypted. Docker service names, private, loopback,
// link-local and tailnet addresses and private DNS suffixes are fine.
func plainHTTPWarning(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || cgnat.Contains(addr) {
			return ""
		}
	} else {
		if !strings.Contains(host, ".") || host == "localhost" {
			return "" // single-label name: a Docker service or local host
		}
		for _, suffix := range privateNameSuffixes {
			if strings.HasSuffix(host, suffix) {
				return ""
			}
		}
	}
	return fmt.Sprintf("HEADSCALE_URL uses plain http to %s: the headscale API key is sent unencrypted unless that path is private (VPN, tailnet). Use https if it crosses a public network", host)
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration like 30s or 12h (got %q)", key, v)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return d, nil
}

// envOrFile reads KEY, falling back to the path named by KEY_FILE.
func envOrFile(key string) (string, error) {
	if v := os.Getenv(key); v != "" {
		return strings.TrimSpace(v), nil
	}
	return envFileOnly(key + "_FILE")
}

func envFileOnly(fileKey string) (string, error) {
	path := os.Getenv(fileKey)
	if path == "" {
		return "", nil
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s (%s): %w", fileKey, path, err)
	}
	return strings.TrimSpace(string(buf)), nil
}

// bcryptHashRe matches a complete bcrypt hash: $2<variant>$<cost>$<22-char
// salt + 31-char digest>. Docker Compose interpolates "$" inside .env files
// and inline compose values, which silently truncates hashes to something
// like "$2b$10$" — catching that here beats every login mysteriously failing.
var bcryptHashRe = regexp.MustCompile(`^\$2[abxy]?\$\d{2}\$[./A-Za-z0-9]{53}$`)

func validateBcryptHash(hash string) error {
	if bcryptHashRe.MatchString(hash) {
		return nil
	}
	if strings.HasPrefix(hash, "$2") {
		return fmt.Errorf(
			"ADMIN_PASSWORD_HASH looks like a truncated bcrypt hash (%d chars, expected 59-60). "+
				"Docker Compose interpolates '$' in .env files and compose values — wrap the hash in "+
				"single quotes in .env (ADMIN_PASSWORD_HASH='$2b$10$...') or double every '$' when "+
				"inlining it in docker-compose.yaml ($$2b$$10$$...)", len(hash))
	}
	return fmt.Errorf("ADMIN_PASSWORD_HASH is not a bcrypt hash — generate one with the hash-password subcommand")
}

// parseTrustedProxies reads a comma-separated list of IP addresses and CIDR
// ranges, e.g. "127.0.0.1, 172.18.0.0/16, fd00::/8".
func parseTrustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, netip.PrefixFrom(p.Addr().Unmap(), p.Bits()).Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP address or CIDR range (example: 127.0.0.1,172.18.0.0/16)", item)
		}
		addr = addr.Unmap()
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}

func normalizeBasePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return "", nil
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if strings.Contains(p, "//") || strings.ContainsAny(p, " ?#") {
		return "", fmt.Errorf("BASE_PATH %q is not a clean URL path", p)
	}
	return p, nil
}

// basePathWarning points out a BASE_PATH that headscale 0.30 uses itself.
// With device approval on (node.device_approval), headscale serves at
// /admin the page it sends a waiting device to. Where a reverse proxy puts
// Head-Control at /admin on headscale's own domain (what the full-stack
// example did before 0.3), that page is hidden behind the Head-Control
// login.
func basePathWarning(basePath string) string {
	if basePath == "/admin" || strings.HasPrefix(basePath, "/admin/") {
		return "BASE_PATH is " + basePath + ", and headscale 0.30 uses /admin itself: with device approval on, it sends a device that waits for approval there. " +
			"If Head-Control shares a domain with headscale, move it to another path such as /head-control, here and in the reverse proxy; on a domain of its own this is harmless"
	}
	return ""
}
