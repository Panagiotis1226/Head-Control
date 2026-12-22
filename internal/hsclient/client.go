// Package hsclient is a typed client for headscale 0.30's own API,
// /api/headscale/v0.
//
// What the client relies on is pinned in testdata/headscale-v0.30.0-*.yaml,
// headscale's OpenAPI document; a contract test checks every call against
// it. IDs are opaque strings, timestamps are RFC 3339, lists are paged,
// errors are application/problem+json and decoded into *Error.
package hsclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// apiV0 is headscale's own API, the one this client speaks.
	apiV0 = "/api/headscale/v0"
	// apiV1 is the frozen API of headscale 0.29 and earlier, removed in
	// 0.33. Only the calls v0 has no form of still go there.
	apiV1 = "/api/v1"
	// apiV2 is the part of Tailscale's API headscale 0.30 serves. It is
	// used for what API v0 does not report (see v2.go).
	apiV2 = "/api/v2"

	// pageSize is the largest page headscale serves. One request then covers
	// any tailnet up to 1000 rows, which matters under its rate limit.
	pageSize = 1000
	// maxPages bounds a list walk against a server that never ends it.
	maxPages = 200
	// maxRetryWait is the longest the client waits before the one retry of
	// a rate-limited request. A longer Retry-After is returned as the error.
	maxRetryWait = 5 * time.Second
)

// Client talks to one headscale server with one API key.
type Client struct {
	base   *url.URL
	apiKey string
	hc     *http.Client
	// sleep waits between a rate-limited request and its retry; tests
	// replace it.
	sleep func(context.Context, time.Duration) error
}

// Option customizes a Client.
type Option func(*Client) error

// WithHTTPClient replaces the underlying http.Client.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) error {
		c.hc = hc
		return nil
	}
}

// WithCACert adds a PEM CA bundle for the headscale server's TLS certificate.
func WithCACert(path string) Option {
	return func(c *Client) error {
		pem, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return fmt.Errorf("no certificates found in %s", path)
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
		c.hc = &http.Client{Transport: transport, Timeout: c.hc.Timeout, CheckRedirect: noRedirect}
		return nil
	}
}

// New builds a Client for the headscale server at baseURL.
func New(baseURL, apiKey string, opts ...Option) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid headscale URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("headscale URL must be http(s), got %q", baseURL)
	}
	c := &Client{
		base:   u,
		apiKey: apiKey,
		hc:     &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect},
		sleep:  sleepContext,
	}
	for _, opt := range opts {
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// noRedirect makes a redirect the answer instead of following it. The API
// never redirects, so one means HEADSCALE_URL is not the final address (http
// in front of https, a proxy that moved it), or a server that should not be
// trusted to choose where the next request goes.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// BaseURL returns the configured headscale base URL.
func (c *Client) BaseURL() string { return c.base.String() }

// APIKeyPrefix returns the prefix segment of the configured API key
// (hskey-api-{prefix}-{secret}; the secret itself may contain hyphens),
// or "" if the key has another format. Me is the authoritative answer to
// "which key is this"; the prefix only labels it before the first call.
func (c *Client) APIKeyPrefix() string {
	parts := strings.SplitN(c.apiKey, "-", 4)
	if len(parts) == 4 && parts[0] == "hskey" && parts[1] == "api" {
		return parts[2]
	}
	// Pre-0.28 keys are "{prefix}.{secret}".
	if i := strings.IndexByte(c.apiKey, '.'); i > 0 {
		return c.apiKey[:i]
	}
	return ""
}

// call is one request to headscale.
type call struct {
	method string
	// path is relative to the API root and starts with a slash. Callers
	// escape each segment with url.PathEscape.
	path  string
	query url.Values
	// body, if non-nil, is sent as JSON.
	body any
	// ifMatch, if set, is sent as If-Match verbatim (an ETag, quotes
	// included).
	ifMatch string
	// legacy sends the call to /api/v1 instead of v0.
	legacy bool
	// v2 sends the call to /api/v2, the part of Tailscale's API headscale
	// serves, instead of v0.
	v2 bool
	// noAuth leaves the API key out, for the calls that need none.
	noAuth bool
	// accept overrides the Accept header (default application/json).
	accept string
}

// reply is what a successful call answered besides its body.
type reply struct {
	status int
	etag   string
	body   []byte
}

// send performs one call, with one retry when headscale's rate limit refuses
// it and names a short wait. out, if non-nil, receives the decoded JSON body.
func (c *Client) send(ctx context.Context, cl call, out any) (*reply, error) {
	var payload []byte
	if cl.body != nil {
		var err error
		if payload, err = json.Marshal(cl.body); err != nil {
			return nil, fmt.Errorf("encoding request: %w", err)
		}
	}
	rp, err := c.once(ctx, cl, payload)
	if he, ok := AsError(err); ok && he.HTTPStatus == http.StatusTooManyRequests &&
		he.RetryAfter > 0 && he.RetryAfter <= maxRetryWait {
		// A refused request was not carried out, so repeating it is safe
		// whatever its method.
		if werr := c.sleep(ctx, he.RetryAfter); werr != nil {
			return nil, err
		}
		rp, err = c.once(ctx, cl, payload)
	}
	if err != nil {
		return nil, err
	}
	if out != nil {
		if err := json.Unmarshal(rp.body, out); err != nil {
			return nil, fmt.Errorf("decoding headscale response: %w", err)
		}
	}
	return rp, nil
}

func (c *Client) once(ctx context.Context, cl call, payload []byte) (*reply, error) {
	root := apiV0
	if cl.v2 {
		root = apiV2
	}
	if cl.legacy {
		root = apiV1
	}
	// An ID is one path segment. "." and ".." are not IDs, and a server or
	// proxy on the way may resolve them to another path, so they never leave.
	for _, seg := range strings.Split(cl.path, "/") {
		if seg == "." || seg == ".." {
			return nil, &Error{HTTPStatus: http.StatusNotFound, Code: CodeNotFound, Title: "Nothing has this ID."}
		}
	}
	// The path arrives escaped. Set both forms so URL.String() sends it as
	// is instead of escaping the "%" signs a second time.
	u := *c.base
	escaped := strings.TrimRight(u.EscapedPath(), "/") + root + cl.path
	unescaped, err := url.PathUnescape(escaped)
	if err != nil {
		return nil, fmt.Errorf("building request path: %w", err)
	}
	u.Path, u.RawPath = unescaped, escaped
	u.RawQuery = ""
	if len(cl.query) > 0 {
		u.RawQuery = cl.query.Encode()
	}

	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, cl.method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	if !cl.noAuth {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	accept := cl.accept
	if accept == "" {
		accept = "application/json"
	}
	// problem+json is listed so an error is never refused as unacceptable.
	req.Header.Set("Accept", accept+", application/problem+json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cl.ifMatch != "" {
		req.Header.Set("If-Match", cl.ifMatch)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, transportError(cl.method, u.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		return nil, &RedirectError{Status: resp.StatusCode, Location: redirectTarget(resp)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("reading headscale response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, parseError(resp, body)
	}
	return &reply{status: resp.StatusCode, etag: resp.Header.Get("ETag"), body: body}, nil
}

// list walks every page of a v0 list and returns its rows. key names the
// member that holds them ("nodes", "users", ...).
func list[T any](ctx context.Context, c *Client, path, key string, query url.Values) ([]T, error) {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("pageSize", strconv.Itoa(pageSize))
	rows := []T{}
	for page := 0; page < maxPages; page++ {
		var out map[string]json.RawMessage
		if _, err := c.send(ctx, call{method: http.MethodGet, path: path, query: q}, &out); err != nil {
			return nil, err
		}
		if raw, ok := out[key]; ok && string(raw) != "null" {
			var part []T
			if err := json.Unmarshal(raw, &part); err != nil {
				return nil, fmt.Errorf("decoding headscale %s: %w", key, err)
			}
			rows = append(rows, part...)
		}
		var next string
		if raw, ok := out["nextPageToken"]; ok {
			_ = json.Unmarshal(raw, &next)
		}
		if next == "" {
			return rows, nil
		}
		if next == q.Get("pageToken") {
			return nil, fmt.Errorf("headscale repeated a page token for %s", path)
		}
		q.Set("pageToken", next)
	}
	return nil, fmt.Errorf("headscale list %s did not end after %d pages", path, maxPages)
}

// etagOf is the If-Match value of a node revision: the ETag is the revision
// in quotes. An empty revision sends no If-Match, and headscale then writes
// whatever the node holds.
func etagOf(revision string) string {
	if revision == "" {
		return ""
	}
	if strings.HasPrefix(revision, `"`) || strings.HasPrefix(revision, `W/"`) {
		return revision
	}
	return `"` + revision + `"`
}

// transportError reports a call that got no answer. It names the host and
// the reason but not the request URL: a path can hold a secret (a
// registration auth ID), and this text ends up in logs and in the history.
func transportError(method, host string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("calling headscale (%s %s): %w", method, host, err)
}

// RedirectError is headscale (or something in front of it) answering an API
// call with a redirect, which is not followed.
type RedirectError struct {
	Status   int
	Location string // scheme and host of the target; "" when none was named
}

func (e *RedirectError) Error() string {
	if e.Location == "" {
		return fmt.Sprintf("headscale answered with a redirect (http %d) instead of the API; check HEADSCALE_URL", e.Status)
	}
	return fmt.Sprintf("headscale answered with a redirect to %s (http %d); set HEADSCALE_URL to the final address", e.Location, e.Status)
}

// redirectTarget is where a redirect points, without path or query.
func redirectTarget(resp *http.Response) string {
	loc, err := resp.Location()
	if err != nil || loc.Host == "" {
		return ""
	}
	return loc.Scheme + "://" + loc.Host
}
