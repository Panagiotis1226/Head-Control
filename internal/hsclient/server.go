package hsclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Health reports whether headscale is healthy, with its warnings. It needs
// a credential, so it doubles as a check of the API key. An unhealthy server
// answers 503 and the error is the problem "unhealthy"; UnhealthyReasons
// reads why. GET /health
func (c *Client) Health(ctx context.Context) (*Health, error) {
	var out Health
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/health"}, &out); err != nil {
		return nil, err
	}
	if out.Warnings == nil {
		out.Warnings = []HealthMessage{}
	}
	return &out, nil
}

// UnhealthyReasons returns the failed checks of an "unhealthy" problem.
func UnhealthyReasons(err error) []HealthMessage {
	he, ok := AsError(err)
	if !ok || he.Code != CodeUnhealthy {
		return nil
	}
	var out []HealthMessage
	decodeDetail(he, "reasons", &out)
	return out
}

// Me says which credential headscale takes this client's API key for: its
// ID, prefix and expiry. GET /me
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var out Me
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/me"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Version returns headscale's build information. It needs no credential.
// GET /version
func (c *Client) Version(ctx context.Context) (*VersionInfo, error) {
	var out VersionInfo
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/version", noAuth: true}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

var versionRe = regexp.MustCompile(`v?(\d+\.\d+\.\d+[0-9A-Za-z.+-]*)`)

// ServerVersion returns the server's version without a leading "v".
//
// It asks API v0 first. A server that does not have that API (headscale
// 0.29 and earlier) is asked through its older unauthenticated /version, so
// the caller can still say which version it found and that it is too old.
func (c *Client) ServerVersion(ctx context.Context) (string, error) {
	info, err := c.Version(ctx)
	if err == nil && info.Version != "" {
		return cleanVersion(info.Version), nil
	}
	if err != nil {
		if _, isProblem := AsError(err); !isProblem {
			return "", err // not reachable at all: the fallback would fail the same way
		}
	}
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + "/version"
	u.RawPath, u.RawQuery = "", ""
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if rerr != nil {
		return "", rerr
	}
	resp, rerr := c.hc.Do(req)
	if rerr != nil {
		return "", rerr
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		return "", rerr
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("headscale /version returned %d", resp.StatusCode)
	}
	text := strings.TrimSpace(string(body))
	// The body may be plain text or JSON ({"version": "..."}).
	var vj struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &vj) == nil && vj.Version != "" {
		text = vj.Version
	}
	return cleanVersion(text), nil
}

func cleanVersion(text string) string {
	if m := versionRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return text
}

// Config returns the configuration headscale runs with, as a YAML document
// with the keys of its configuration file. Secrets are "<redacted>". With
// docs, each key carries its documentation as a comment. GET /config
func (c *Client) Config(ctx context.Context, docs bool) (string, error) {
	q := url.Values{}
	if !docs {
		q.Set("docs", "false")
	}
	rp, err := c.send(ctx, call{method: http.MethodGet, path: "/config", query: q, accept: "application/yaml"}, nil)
	if err != nil {
		return "", err
	}
	return string(rp.body), nil
}

// ListTags returns every tag a node has or the policy defines, with the
// nodes that have it. nodeID, if set, keeps the tags of that node.
// GET /tags
func (c *Client) ListTags(ctx context.Context, nodeID string) ([]Tag, error) {
	q := url.Values{}
	if nodeID != "" {
		q.Set("node", nodeID)
	}
	return list[Tag](ctx, c, "/tags", "tags", q)
}
