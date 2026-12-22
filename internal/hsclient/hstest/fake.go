// Package hstest provides an in-memory fake of headscale 0.30's API v0 for
// tests. It reproduces what Head-Control depends on: Bearer auth on every
// route but /version, paged lists, application/problem+json errors with
// headscale's codes and statuses, 201 on create and 204 on revoke, node
// revisions and policy ETags with If-Match, keys that are revoked instead
// of deleted, auth requests, device approval and policy modes.
//
// The fake was written against a real headscale v0.30.0 pre-release; the
// client's live test (hsclient.TestLive) runs the same expectations against
// the real server.
package hstest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"

	"github.com/panagiotis1226/head-control/internal/hsclient"
)

const (
	v0 = "/api/headscale/v0"
	v1 = "/api/v1"
	v2 = "/api/v2"
)

// Fake is an in-memory headscale. Create it with New, point an
// hsclient.Client at URL(), and change its state directly (under Mu) in
// tests.
type Fake struct {
	Server *httptest.Server

	Mu      sync.Mutex
	APIKey  string // the key the fake accepts
	Version string // reported by /version, without the leading "v"

	PolicyMode string // "database" or "file"
	// PolicyPath is the policy file in file mode. A reload reads it.
	PolicyPath string
	Policy     string // the policy in force; "" when nothing is stored
	PolicyAt   *time.Time

	Users    []*hsclient.User
	Nodes    []*hsclient.Node
	AuthKeys []*hsclient.AuthKey // Key holds the secret; lists leave it out
	APIKeys  []*hsclient.APIKey
	// OAuthClients are the OAuth clients; Key holds the secret, which lists
	// leave out.
	OAuthClients []*hsclient.OAuthClient
	// AuthRequests are the requests machines wait for an answer to, by auth
	// ID. Routes holds the routes a made-up node advertises once registered.
	AuthRequests map[string]*hsclient.AuthRequest
	Routes       map[string][]string

	// RemoteUpdates are the nodes, by ID, that allow an update of their
	// Tailscale client from the server (tailscale set --auto-update).
	RemoteUpdates map[string]bool

	// Devices is what /api/v2 reports about a node beyond API v0, by node
	// ID; a node without an entry reports nothing. Updating holds the nodes
	// with a client update going on.
	Devices  map[string]hsclient.Device
	Updating map[string]bool

	// Config is the YAML answer of GET /config.
	Config string
	// Warnings are the warnings of GET /health.
	Warnings []hsclient.HealthMessage
	// Unhealthy makes GET /health answer 503 with the problem "unhealthy".
	Unhealthy bool
	// RateLimited is how many of the next requests are refused with 429.
	RateLimited int
	// RetryAfter is the Retry-After of those refusals, in seconds.
	RetryAfter int
	// MaxPage caps the page size, to exercise paging with few rows. Zero
	// means headscale's own cap of 1000.
	MaxPage int
	// Pre030 makes the fake act like headscale 0.29: no API v0, and a plain
	// text /version.
	Pre030 bool
	// Requests counts the requests the fake answered, by "METHOD path".
	Requests map[string]int

	nextID  int64
	nextRev int64
}

// New starts a fake headscale accepting apiKey.
func New(apiKey string) *Fake {
	now := time.Now().UTC().Truncate(time.Second)
	f := &Fake{
		APIKey:       apiKey,
		Version:      "0.30.0-beta.1",
		PolicyMode:   hsclient.PolicyModeDatabase,
		Policy:       `{"acls":[{"action":"accept","src":["*"],"dst":["*:*"]}]}`,
		PolicyAt:     &now,
		AuthRequests: map[string]*hsclient.AuthRequest{},
		Routes:       map[string][]string{},
		Requests:     map[string]int{},
		Config:       "node:\n  device_approval: false\npolicy:\n  mode: database\ndns:\n  magic_dns: true\n  base_domain: example.internal\n",
		RetryAfter:   1,
		nextID:       1,
		nextRev:      1,
	}
	// The key the fake accepts has a record like any other, so GET /me and
	// the list of API keys can name it.
	expiry := now.Add(90 * 24 * time.Hour)
	f.APIKeys = append(f.APIKeys, &hsclient.APIKey{
		ID: f.id(), Prefix: prefixOf(apiKey), Expiry: &expiry, Created: &now,
	})
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

// Close shuts the fake down.
func (f *Fake) Close() { f.Server.Close() }

// URL returns the fake's base URL.
func (f *Fake) URL() string { return f.Server.URL }

func (f *Fake) id() string {
	v := f.nextID
	f.nextID++
	return strconv.FormatInt(v, 10)
}

func (f *Fake) rev() string {
	v := f.nextRev
	f.nextRev++
	return fmt.Sprintf("%016x", v)
}

// OwnKey returns the record of the API key the fake accepts.
func (f *Fake) OwnKey() *hsclient.APIKey { return f.APIKeys[0] }

// AddUser seeds a user and returns it.
func (f *Fake) AddUser(name string) *hsclient.User {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return f.addUser(name)
}

func (f *Fake) addUser(name string) *hsclient.User {
	u := &hsclient.User{
		ID: f.id(), Name: name, LoginName: name, Provider: hsclient.ProviderLocal,
		Nodes: []hsclient.NodeRef{}, Created: time.Now().UTC().Truncate(time.Second),
	}
	f.Users = append(f.Users, u)
	return u
}

// AddNode seeds a connected node owned by user, advertising the given
// routes, and returns it. A nil user makes a node tagged "tag:seed".
func (f *Fake) AddNode(user *hsclient.User, name string, advertised ...string) *hsclient.Node {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	n := f.newNode(user, name, advertised)
	n.ConnectedToControl = true
	n.RegisterMethod = hsclient.RegisterMethodAuthKey
	n.ClientVersion = "1.94.1"
	n.OS = "linux"
	return n
}

func (f *Fake) newNode(user *hsclient.User, name string, advertised []string) *hsclient.Node {
	now := time.Now().UTC().Truncate(time.Second)
	id := f.id()
	if advertised == nil {
		advertised = []string{}
	}
	n := &hsclient.Node{
		ID:               id,
		Name:             name,
		Hostname:         name,
		FQDN:             name + ".example.internal",
		Owner:            ownerOf(user, nil),
		Addresses:        []string{"100.64.0." + id, "fd7a:115c:a1e0::" + id},
		LastSeen:         &now,
		Created:          now,
		EnabledRoutes:    []string{},
		AdvertisedRoutes: advertised,
		ServingRoutes:    []string{},
		Approved:         true,
		MachineKey:       "mkey:" + strings.Repeat("0", 8) + name,
		NodeKey:          "nodekey:" + strings.Repeat("0", 8) + name,
		DiscoKey:         "discokey:" + strings.Repeat("0", 8) + name,
		Attributes:       map[string]string{},
		Revision:         f.rev(),
		Problems:         []string{},
	}
	if user == nil {
		n.Owner = ownerOf(nil, []string{"tag:seed"})
	}
	f.Nodes = append(f.Nodes, n)
	return n
}

// AddAuthRequest seeds a registration a machine waits for, under authID.
func (f *Fake) AddAuthRequest(authID, hostname string, routes ...string) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.AuthRequests[authID] = &hsclient.AuthRequest{ID: authID, Kind: hsclient.AuthRequestRegistration, Hostname: hostname}
	f.Routes[authID] = routes
}

// AddSSHCheck seeds an SSH check between two nodes, under authID.
func (f *Fake) AddSSHCheck(authID string, src, dst *hsclient.Node) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.AuthRequests[authID] = &hsclient.AuthRequest{
		ID: authID, Kind: hsclient.AuthRequestSSHCheck,
		Source:      &hsclient.NodeRef{ID: src.ID, Name: src.Name},
		Destination: &hsclient.NodeRef{ID: dst.ID, Name: dst.Name},
	}
}

func ownerOf(user *hsclient.User, tags []string) hsclient.Owner {
	if tags == nil {
		tags = []string{}
	}
	o := hsclient.Owner{Tags: tags}
	if user != nil && len(tags) == 0 {
		o.User = &hsclient.OwnerUser{
			ID: user.ID, Name: user.Name, LoginName: user.LoginName,
			DisplayName: user.DisplayName, Email: user.Email,
		}
	}
	return o
}

// ---- HTTP plumbing ----

type problemOpt func(map[string]any)

func withDetails(details map[string]any) problemOpt {
	return func(p map[string]any) { p["details"] = details }
}

// withObject names the object the problem is about.
func withObject(kind, id, name string) problemOpt {
	return func(p map[string]any) { p["object"] = map[string]string{"kind": kind, "id": id, "name": name} }
}

func withField(location, message string) problemOpt {
	return func(p map[string]any) {
		p["errors"] = append(p["errors"].([]map[string]string), map[string]string{"location": location, "message": message})
	}
}

var problemStatus = map[string]int{
	hsclient.CodeUnauthorized:        http.StatusUnauthorized,
	hsclient.CodeNotFound:            http.StatusNotFound,
	hsclient.CodeInvalidRequest:      http.StatusBadRequest,
	hsclient.CodeInvalidField:        http.StatusUnprocessableEntity,
	"invalid_page_token":             http.StatusUnprocessableEntity,
	"empty_patch":                    http.StatusUnprocessableEntity,
	"owner_conflict":                 http.StatusUnprocessableEntity,
	"tags_required":                  http.StatusUnprocessableEntity,
	hsclient.CodeNameTaken:           http.StatusConflict,
	hsclient.CodeEmailTaken:          http.StatusConflict,
	hsclient.CodeUserManagedByOIDC:   http.StatusConflict,
	hsclient.CodeUserHasNodes:        http.StatusConflict,
	hsclient.CodeUserChanged:         http.StatusConflict,
	hsclient.CodeTagsNotPermitted:    http.StatusUnprocessableEntity,
	hsclient.CodeInvalidScope:        http.StatusUnprocessableEntity,
	hsclient.CodeScopeRequiresTags:   http.StatusUnprocessableEntity,
	hsclient.CodeExpiryRequired:      http.StatusUnprocessableEntity,
	hsclient.CodeExpiryInPast:        http.StatusUnprocessableEntity,
	hsclient.CodeAuthRequestKind:     http.StatusConflict,
	hsclient.CodeRegistrationRefused: http.StatusConflict,
	hsclient.CodeUpdateRefused:       http.StatusConflict,
	hsclient.CodePolicyInvalid:       http.StatusUnprocessableEntity,
	hsclient.CodePolicyReadOnly:      http.StatusConflict,
	hsclient.CodePreconditionFailed:  http.StatusPreconditionFailed,
	hsclient.CodeUnhealthy:           http.StatusServiceUnavailable,
	hsclient.CodeRateLimited:         http.StatusTooManyRequests,
	hsclient.CodeInternal:            http.StatusInternalServerError,
	"method_not_allowed":             http.StatusMethodNotAllowed,
}

// problem answers an application/problem+json document the way API v0 does.
func problem(w http.ResponseWriter, code, detail string, opts ...problemOpt) {
	status, ok := problemStatus[code]
	if !ok {
		panic("hstest: no status for problem code " + code)
	}
	p := map[string]any{
		"type":      "https://headscale.net/stable/ref/api/problems/#" + code,
		"title":     strings.ReplaceAll(code, "_", " "),
		"status":    status,
		"code":      code,
		"detail":    detail,
		"requestId": "FAKEREQUEST1",
		"object":    nil,
		"errors":    []map[string]string{},
		"details":   map[string]any{},
	}
	for _, opt := range opts {
		opt(p)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(p)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	problem(w, hsclient.CodeNotFound, "Nothing has this ID.")
}

// readBody decodes a JSON object body into v. An empty body leaves v alone.
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, _ := io.ReadAll(r.Body)
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := json.Unmarshal(raw, v); err != nil {
		problem(w, hsclient.CodeInvalidRequest, "The body is not valid JSON.")
		return false
	}
	return true
}

// page answers one page of rows under key, with nextPageToken when more
// follow. The token is the offset of the next row.
func (f *Fake) page(w http.ResponseWriter, r *http.Request, key string, rows []any) {
	q := r.URL.Query()
	size := 25
	if raw := q.Get("pageSize"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("query.pageSize", "is not between 1 and 1000"))
			return
		}
		size = n
	}
	if f.MaxPage > 0 && size > f.MaxPage {
		size = f.MaxPage
	}
	start := 0
	if tok := q.Get("pageToken"); tok != "" {
		raw, err := base64.RawURLEncoding.DecodeString(tok)
		n, cerr := strconv.Atoi(string(raw))
		if err != nil || cerr != nil || n < 0 || n > len(rows) {
			problem(w, "invalid_page_token", "The page token is not one this list gave.")
			return
		}
		start = n
	}
	end := start + size
	if end > len(rows) {
		end = len(rows)
	}
	out := map[string]any{key: rows[start:end]}
	if end < len(rows) {
		out["nextPageToken"] = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
	}
	writeJSON(w, http.StatusOK, out)
}

var (
	reNode       = regexp.MustCompile(`^/nodes/([^/]+)$`)
	reNodeAction = regexp.MustCompile(`^/nodes/([^/]+)/(expire|tags|routes|approval|update-client)$`)
	reUser       = regexp.MustCompile(`^/users/([^/]+)$`)
	reAuthKey    = regexp.MustCompile(`^/auth-keys/([^/]+)$`)
	reAPIKey     = regexp.MustCompile(`^/api-keys/([^/]+)$`)
	reOAuth      = regexp.MustCompile(`^/oauth-clients/([^/]+)$`)
	reAuthReq    = regexp.MustCompile(`^/auth-requests/([^/]+)$`)
	reAuthReqAct = regexp.MustCompile(`^/auth-requests/([^/]+)/(register|approve|reject)$`)
)

func (f *Fake) handle(w http.ResponseWriter, r *http.Request) {
	f.Mu.Lock()
	defer f.Mu.Unlock()

	path, method := r.URL.Path, r.Method
	f.Requests[method+" "+path]++

	// The unauthenticated /version at the root exists in every release.
	if path == "/version" {
		if f.Pre030 {
			io.WriteString(w, "v"+f.Version)
			return
		}
		writeJSON(w, http.StatusOK, f.versionInfo())
		return
	}

	if strings.HasPrefix(path, v1+"/") {
		f.handleLegacy(w, r, strings.TrimPrefix(path, v1))
		return
	}
	if strings.HasPrefix(path, v2+"/") && !f.Pre030 {
		f.handleV2(w, r, strings.TrimPrefix(path, v2))
		return
	}
	if !strings.HasPrefix(path, v0+"/") || f.Pre030 {
		http.NotFound(w, r)
		return
	}
	path = strings.TrimPrefix(path, v0)

	if f.RateLimited > 0 {
		f.RateLimited--
		w.Header().Set("Retry-After", strconv.Itoa(f.RetryAfter))
		problem(w, hsclient.CodeRateLimited, "The client's address sent more requests than api.rate_limit allows.")
		return
	}

	if path == "/version" && method == http.MethodGet {
		writeJSON(w, http.StatusOK, f.versionInfo())
		return
	}

	own := f.OwnKey()
	if r.Header.Get("Authorization") != "Bearer "+f.APIKey || f.keyState(own) != hsclient.KeyStateValid {
		problem(w, hsclient.CodeUnauthorized, "The credential is missing, unknown, expired or revoked.")
		return
	}
	now := time.Now().UTC()
	own.LastSeen = &now

	switch {
	// ---- server ----
	case path == "/health" && method == http.MethodGet:
		if f.Unhealthy {
			problem(w, hsclient.CodeUnhealthy, "The server cannot reach its database.", withDetails(map[string]any{
				"reasons": []map[string]any{{"code": "database_unreachable", "message": "The database does not answer.", "details": map[string]any{}}},
			}))
			return
		}
		warnings := f.Warnings
		if warnings == nil {
			warnings = []hsclient.HealthMessage{}
		}
		writeJSON(w, http.StatusOK, hsclient.Health{Healthy: true, DatabaseConnectivity: true, Warnings: warnings})

	case path == "/me" && method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"principal": map[string]any{"kind": "apiKey", "identity": nil, "user": nil},
			"credential": map[string]any{
				"kind": "apiKey", "id": own.ID, "prefix": own.Prefix, "expiry": own.Expiry, "owner": nil, "client": nil,
			},
			"authorization": map[string]any{"scopes": []string{"all"}, "tags": nil, "resources": "all"},
		})

	case path == "/config" && method == http.MethodGet:
		w.Header().Set("Content-Type", "application/yaml")
		io.WriteString(w, f.Config)

	case path == "/tags" && method == http.MethodGet:
		f.listTags(w, r)

	// ---- users ----
	case path == "/users" && method == http.MethodGet:
		q := r.URL.Query()
		rows := []any{}
		for _, u := range f.Users {
			if (q.Get("name") == "" || u.Name == q.Get("name")) && (q.Get("email") == "" || u.Email == q.Get("email")) {
				rows = append(rows, f.userView(u))
			}
		}
		f.page(w, r, "users", rows)

	case path == "/users" && method == http.MethodPost:
		var req hsclient.CreateUserRequest
		if !readBody(w, r, &req) {
			return
		}
		if !validUsername(req.Name) {
			problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.name", "is not a valid username"))
			return
		}
		if f.nameTaken(req.Name, "") {
			problem(w, hsclient.CodeNameTaken, "Another user has this name.")
			return
		}
		if req.Email != "" && f.emailTaken(req.Email, "") {
			problem(w, hsclient.CodeEmailTaken, "Another user has this email.")
			return
		}
		u := f.addUser(req.Name)
		u.DisplayName, u.Email, u.ProfilePicURL = req.DisplayName, req.Email, req.ProfilePicURL
		w.Header().Set("Location", v0+"/users/"+u.ID)
		writeJSON(w, http.StatusCreated, f.userView(u))

	case reUser.MatchString(path):
		f.handleUser(w, r, reUser.FindStringSubmatch(path)[1])

	// ---- nodes ----
	case path == "/nodes" && method == http.MethodGet:
		q := r.URL.Query()
		rows := []any{}
		for _, n := range f.Nodes {
			if q.Get("user") != "" && (n.Owner.User == nil || n.Owner.User.ID != q.Get("user")) {
				continue
			}
			if q.Get("tag") != "" && !contains(n.Owner.Tags, q.Get("tag")) {
				continue
			}
			if a := q.Get("approved"); a != "" && strconv.FormatBool(n.Approved) != a {
				continue
			}
			rows = append(rows, f.nodeView(n))
		}
		f.page(w, r, "nodes", rows)

	case reNode.MatchString(path):
		f.handleNode(w, r, reNode.FindStringSubmatch(path)[1], "")

	case reNodeAction.MatchString(path):
		m := reNodeAction.FindStringSubmatch(path)
		f.handleNode(w, r, m[1], m[2])

	case path == "/debug/nodes" && method == http.MethodPost:
		var req hsclient.DebugNodeRequest
		if !readBody(w, r, &req) {
			return
		}
		if !strings.HasPrefix(req.AuthID, "hskey-authreq-") || req.Hostname == "" {
			problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.authId", "is not an auth ID"))
			return
		}
		ar := &hsclient.AuthRequest{ID: req.AuthID, Kind: hsclient.AuthRequestRegistration, Hostname: req.Hostname}
		f.AuthRequests[req.AuthID] = ar
		f.Routes[req.AuthID] = req.Routes
		writeJSON(w, http.StatusCreated, ar)

	// ---- auth requests ----
	case reAuthReq.MatchString(path) && method == http.MethodGet:
		ar, ok := f.AuthRequests[reAuthReq.FindStringSubmatch(path)[1]]
		if !ok {
			notFound(w)
			return
		}
		writeJSON(w, http.StatusOK, ar)

	case reAuthReqAct.MatchString(path) && method == http.MethodPost:
		m := reAuthReqAct.FindStringSubmatch(path)
		f.answerAuthRequest(w, r, m[1], m[2])

	// ---- auth keys ----
	case path == "/auth-keys" && method == http.MethodGet:
		q := r.URL.Query()
		rows := []any{}
		for _, k := range f.AuthKeys {
			if q.Get("user") != "" && (k.Owner.User == nil || k.Owner.User.ID != q.Get("user")) {
				continue
			}
			if q.Get("tag") != "" && !contains(k.Owner.Tags, q.Get("tag")) {
				continue
			}
			rows = append(rows, f.authKeyView(k, false))
		}
		f.page(w, r, "authKeys", rows)

	case path == "/auth-keys" && method == http.MethodPost:
		f.createAuthKey(w, r)

	case reAuthKey.MatchString(path):
		k := f.findAuthKey(reAuthKey.FindStringSubmatch(path)[1])
		switch {
		case k == nil:
			notFound(w)
		case method == http.MethodGet:
			writeJSON(w, http.StatusOK, f.authKeyView(k, false))
		case method == http.MethodDelete:
			if k.Revoked == nil {
				k.Revoked = &now
				removal := now.Add(7 * 24 * time.Hour)
				k.Removal = &removal
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			problem(w, "method_not_allowed", "The method is not allowed here.")
		}

	// ---- API keys ----
	case path == "/api-keys" && method == http.MethodGet:
		rows := []any{}
		for _, k := range f.APIKeys {
			if u := r.URL.Query().Get("user"); u != "" && (k.Owner == nil || k.Owner.User == nil || k.Owner.User.ID != u) {
				continue
			}
			rows = append(rows, f.apiKeyView(k, false))
		}
		f.page(w, r, "apiKeys", rows)

	case path == "/api-keys" && method == http.MethodPost:
		var req struct {
			Expiry *time.Time `json:"expiry"`
			UserID string     `json:"userId"`
		}
		if !readBody(w, r, &req) {
			return
		}
		if !f.checkExpiry(w, req.Expiry) {
			return
		}
		prefix := "pfx" + f.id()
		k := &hsclient.APIKey{ID: f.id(), Prefix: prefix, Key: "hskey-api-" + prefix + "-secret", Expiry: req.Expiry, Created: &now}
		if req.UserID != "" {
			u := f.findUser(req.UserID)
			if u == nil {
				problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.userId", "no user has this ID"))
				return
			}
			o := ownerOf(u, nil)
			k.Owner = &o
		}
		f.APIKeys = append(f.APIKeys, k)
		w.Header().Set("Location", v0+"/api-keys/"+k.ID)
		writeJSON(w, http.StatusCreated, f.apiKeyView(k, true))

	case reAPIKey.MatchString(path):
		k := f.findAPIKey(reAPIKey.FindStringSubmatch(path)[1])
		switch {
		case k == nil:
			notFound(w)
		case method == http.MethodGet:
			writeJSON(w, http.StatusOK, f.apiKeyView(k, false))
		case method == http.MethodDelete:
			if k.Revoked == nil {
				k.Revoked = &now
				removal := now.Add(7 * 24 * time.Hour)
				k.Removal = &removal
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			problem(w, "method_not_allowed", "The method is not allowed here.")
		}

	// ---- OAuth clients ----
	case path == "/oauth-clients" && method == http.MethodGet:
		rows := []any{}
		for _, c := range f.OAuthClients {
			rows = append(rows, oauthView(c, false))
		}
		f.page(w, r, "oauthClients", rows)

	case path == "/oauth-clients" && method == http.MethodPost:
		f.createOAuthClient(w, r)

	case reOAuth.MatchString(path):
		id := reOAuth.FindStringSubmatch(path)[1]
		var c *hsclient.OAuthClient
		for _, x := range f.OAuthClients {
			if x.ID == id {
				c = x
			}
		}
		switch {
		case c == nil:
			notFound(w)
		case method == http.MethodGet:
			writeJSON(w, http.StatusOK, oauthView(c, false))
		case method == http.MethodDelete:
			if c.Revoked == nil {
				c.Revoked = &now
				removal := now.Add(7 * 24 * time.Hour)
				c.Removal = &removal
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			problem(w, "method_not_allowed", "The method is not allowed here.")
		}

	// ---- policy ----
	case path == "/policy" && method == http.MethodGet:
		f.writePolicy(w, true)

	case path == "/policy" && method == http.MethodPut:
		var req struct {
			Policy string `json:"policy"`
		}
		if !readBody(w, r, &req) {
			return
		}
		dryRun := r.URL.Query().Get("dryRun") == "true"
		if f.PolicyMode == hsclient.PolicyModeFile && !dryRun {
			problem(w, hsclient.CodePolicyReadOnly, "The policy is read from a file (policy.mode: file); change the file and reload.")
			return
		}
		if im := r.Header.Get("If-Match"); im != "" && im != f.policyETag() && !dryRun {
			problem(w, hsclient.CodePreconditionFailed, "The policy changed since it was read. Nothing was written; read it again.")
			return
		}
		if !f.checkPolicy(w, req.Policy) {
			return
		}
		if dryRun {
			writeJSON(w, http.StatusOK, hsclient.Policy{Policy: req.Policy, Mode: f.PolicyMode, Path: f.PolicyPath})
			return
		}
		f.Policy = req.Policy
		f.PolicyAt = &now
		f.writePolicy(w, true)

	case path == "/policy/reload" && method == http.MethodPost:
		if f.PolicyMode == hsclient.PolicyModeFile {
			raw, err := os.ReadFile(f.PolicyPath)
			if err != nil {
				problem(w, hsclient.CodePolicyInvalid, "The policy file cannot be read. The policy in force stays.", withDetails(map[string]any{
					"policyErrors":     []map[string]any{{"message": "reading the policy file: " + err.Error(), "line": nil, "column": nil}},
					"policyErrorCount": 1, "failedTests": []any{}, "failedTestCount": 0, "testsNotRun": 0,
				}))
				return
			}
			if !f.checkPolicy(w, string(raw)) {
				return
			}
			f.Policy = string(raw)
		}
		f.writePolicy(w, true)

	default:
		problem(w, hsclient.CodeNotFound, "No such route: "+method+" "+path)
	}
}

func (f *Fake) versionInfo() map[string]any {
	return map[string]any{
		"version": "v" + f.Version, "commit": "0000000000000000000000000000000000000000",
		"buildTime": "2026-12-22T00:00:00Z", "dirty": false,
		"go": map[string]string{"version": "go1.27.5", "os": "linux", "arch": "amd64"},
	}
}

// ---- users ----

func (f *Fake) handleUser(w http.ResponseWriter, r *http.Request, id string) {
	u := f.findUser(id)
	if u == nil {
		notFound(w)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, f.userView(u))

	case http.MethodPatch:
		var up hsclient.UserUpdate
		if !readBody(w, r, &up) {
			return
		}
		if up.Name == nil && up.DisplayName == nil && up.Email == nil && up.ProfilePicURL == nil {
			problem(w, "empty_patch", "The patch changes nothing.")
			return
		}
		if u.Provider == hsclient.ProviderOIDC {
			problem(w, hsclient.CodeUserManagedByOIDC, "The user comes from OIDC and is changed there.")
			return
		}
		if up.Name != nil {
			if !validUsername(*up.Name) {
				problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.name", "is not a valid username"))
				return
			}
			if f.nameTaken(*up.Name, u.ID) {
				problem(w, hsclient.CodeNameTaken, "Another user has this name.")
				return
			}
		}
		if up.Email != nil && *up.Email != "" && f.emailTaken(*up.Email, u.ID) {
			problem(w, hsclient.CodeEmailTaken, "Another user has this email.")
			return
		}
		if up.Name != nil {
			u.Name, u.LoginName = *up.Name, *up.Name
		}
		if up.DisplayName != nil {
			u.DisplayName = *up.DisplayName
		}
		if up.Email != nil {
			u.Email = *up.Email
		}
		if up.ProfilePicURL != nil {
			u.ProfilePicURL = *up.ProfilePicURL
		}
		// What refers to the user shows its new details.
		for _, n := range f.Nodes {
			if n.Owner.User != nil && n.Owner.User.ID == u.ID {
				n.Owner = ownerOf(u, nil)
			}
		}
		for _, k := range f.AuthKeys {
			if k.Owner.User != nil && k.Owner.User.ID == u.ID {
				k.Owner = ownerOf(u, nil)
			}
		}
		writeJSON(w, http.StatusOK, f.userView(u))

	case http.MethodDelete:
		q := r.URL.Query()
		plan := hsclient.DeletedUser{Nodes: []hsclient.NodeRef{}}
		fingerprint := "user " + u.ID
		for _, n := range f.Nodes {
			if n.Owner.User != nil && n.Owner.User.ID == u.ID {
				plan.Nodes = append(plan.Nodes, hsclient.NodeRef{ID: n.ID, Name: n.Name})
				fingerprint += " node " + n.ID
			}
		}
		for _, k := range f.AuthKeys {
			if k.Owner.User != nil && k.Owner.User.ID == u.ID {
				plan.AuthKeyCount++
				fingerprint += " authkey " + k.ID
			}
		}
		for _, k := range f.APIKeys {
			if k.Owner != nil && k.Owner.User != nil && k.Owner.User.ID == u.ID {
				plan.APIKeyCount++
				fingerprint += " apikey " + k.ID
			}
		}
		h := fnv.New64a()
		h.Write([]byte(fingerprint))
		plan.Expect = fmt.Sprintf("%016x", h.Sum64())

		withNodes := q.Get("withNodes") == "true"
		if len(plan.Nodes) > 0 && !withNodes {
			problem(w, hsclient.CodeUserHasNodes, "The user still has nodes; delete them first, or send withNodes=true.",
				withDetails(map[string]any{"nodes": plan.Nodes}))
			return
		}
		if exp := q.Get("expect"); exp != "" && exp != plan.Expect {
			problem(w, hsclient.CodeUserChanged, "A node or a key of the user came or went since the dry run. Nothing was removed.")
			return
		}
		if q.Get("dryRun") == "true" {
			writeJSON(w, http.StatusOK, plan)
			return
		}
		f.Nodes = keep(f.Nodes, func(n *hsclient.Node) bool { return n.Owner.User == nil || n.Owner.User.ID != u.ID })
		f.AuthKeys = keep(f.AuthKeys, func(k *hsclient.AuthKey) bool { return k.Owner.User == nil || k.Owner.User.ID != u.ID })
		f.APIKeys = keep(f.APIKeys, func(k *hsclient.APIKey) bool {
			return k.Owner == nil || k.Owner.User == nil || k.Owner.User.ID != u.ID
		})
		f.Users = keep(f.Users, func(x *hsclient.User) bool { return x.ID != u.ID })
		writeJSON(w, http.StatusOK, plan)

	default:
		problem(w, "method_not_allowed", "The method is not allowed here.")
	}
}

func (f *Fake) userView(u *hsclient.User) hsclient.User {
	out := *u
	out.Nodes = []hsclient.NodeRef{}
	for _, n := range f.Nodes {
		if n.Owner.User != nil && n.Owner.User.ID == u.ID {
			out.Nodes = append(out.Nodes, hsclient.NodeRef{ID: n.ID, Name: n.Name})
		}
	}
	out.NodeCount = len(out.Nodes)
	return out
}

func (f *Fake) nameTaken(name, exceptID string) bool {
	for _, u := range f.Users {
		if u.ID != exceptID && strings.EqualFold(u.Name, name) {
			return true
		}
	}
	return false
}

func (f *Fake) emailTaken(email, exceptID string) bool {
	for _, u := range f.Users {
		if u.ID != exceptID && strings.EqualFold(u.Email, email) {
			return true
		}
	}
	return false
}

// ---- nodes ----

func (f *Fake) handleNode(w http.ResponseWriter, r *http.Request, id, action string) {
	n := f.findNode(id)
	if n == nil {
		notFound(w)
		return
	}
	method := r.Method
	if action == "" && method == http.MethodGet {
		f.writeNode(w, http.StatusOK, n)
		return
	}
	if im := r.Header.Get("If-Match"); im != "" && im != `"`+n.Revision+`"` {
		problem(w, hsclient.CodePreconditionFailed, "The node changed since its revision was read. Nothing was written; read it again.")
		return
	}
	now := time.Now().UTC()
	switch {
	case action == "" && method == http.MethodDelete:
		f.Nodes = keep(f.Nodes, func(x *hsclient.Node) bool { return x.ID != id })
		w.WriteHeader(http.StatusNoContent)
		return

	case action == "" && method == http.MethodPatch:
		var patch map[string]json.RawMessage
		if !readBody(w, r, &patch) {
			return
		}
		rawName, hasName := patch["name"]
		rawExpiry, hasExpiry := patch["expiry"]
		if !hasName && !hasExpiry {
			problem(w, "empty_patch", "The patch changes nothing.")
			return
		}
		name, expiry := n.Name, n.Expiry
		if hasName {
			if json.Unmarshal(rawName, &name) != nil {
				problem(w, hsclient.CodeInvalidField, "A field is not valid.", withField("body.name", "is not a string"))
				return
			}
			if name == "" {
				name = n.Hostname
			}
			if !validHostname(name) {
				problem(w, hsclient.CodeInvalidField, "A field is not valid.", withField("body.name", "is not a DNS label: letters, digits and '-', not at either end, at most 63"))
				return
			}
			for _, other := range f.Nodes {
				if other.ID != n.ID && other.Name == name {
					problem(w, hsclient.CodeNameTaken, "Another node has this name.")
					return
				}
			}
		}
		if hasExpiry {
			var text *string
			if json.Unmarshal(rawExpiry, &text) != nil {
				problem(w, hsclient.CodeInvalidField, "A field is not valid.", withField("body.expiry", "is not a time, \"now\" or null"))
				return
			}
			switch {
			case text == nil:
				expiry = nil
			case *text == "now":
				expiry = &now
			default:
				at, err := time.Parse(time.RFC3339, *text)
				if err != nil {
					problem(w, hsclient.CodeInvalidField, "A field is not valid.", withField("body.expiry", "is not an RFC 3339 time"))
					return
				}
				if !at.After(now) {
					problem(w, hsclient.CodeExpiryInPast, "The expiry is in the past.")
					return
				}
				expiry = &at
			}
		}
		n.Name, n.Expiry = name, expiry
		n.FQDN = name + ".example.internal"

	case action == "expire" && method == http.MethodPost:
		n.Expiry = &now
		n.ConnectedToControl = false

	case action == "tags" && method == http.MethodPut:
		var req struct {
			Tags []string `json:"tags"`
		}
		if !readBody(w, r, &req) {
			return
		}
		if len(req.Tags) == 0 {
			problem(w, "tags_required", "A node needs at least one tag; the API cannot give a tagged node back to a user.")
			return
		}
		if !f.checkTags(w, req.Tags) {
			return
		}
		sort.Strings(req.Tags)
		n.Owner = ownerOf(nil, req.Tags)

	case action == "routes" && method == http.MethodPut:
		var req struct {
			Routes []string `json:"routes"`
		}
		if !readBody(w, r, &req) {
			return
		}
		// Whole-list replacement; one exit prefix approves both.
		set := map[string]bool{}
		for _, rt := range req.Routes {
			set[rt] = true
		}
		if set["0.0.0.0/0"] || set["::/0"] {
			set["0.0.0.0/0"], set["::/0"] = true, true
		}
		n.EnabledRoutes = sortedKeys(set)
		n.ServingRoutes = []string{}
		for _, rt := range n.AdvertisedRoutes {
			if set[rt] && n.ConnectedToControl {
				n.ServingRoutes = append(n.ServingRoutes, rt)
			}
		}

	case action == "approval" && method == http.MethodPut:
		var req struct {
			Approved *bool `json:"approved"`
		}
		if !readBody(w, r, &req) {
			return
		}
		if req.Approved == nil {
			problem(w, hsclient.CodeInvalidField, "A field is not valid.", withField("body.approved", "is required"))
			return
		}
		n.Approved = *req.Approved

	case action == "update-client" && method == http.MethodPost:
		reason := ""
		switch {
		case !f.RemoteUpdates[n.ID]:
			reason = "updatesNotAllowed"
		case !n.ConnectedToControl:
			reason = "notConnected"
		}
		if reason != "" {
			problem(w, hsclient.CodeUpdateRefused, "The node did not start the update; details.reason says why.",
				withObject("node", n.ID, n.Name), withDetails(map[string]any{"reason": reason, "clientError": ""}))
			return
		}
		n.UpdateAvailable = false

	default:
		problem(w, "method_not_allowed", "The method is not allowed here.")
		return
	}
	n.Revision = f.rev()
	f.writeNode(w, http.StatusOK, n)
}

func (f *Fake) nodeView(n *hsclient.Node) hsclient.Node {
	out := *n
	out.Expired = n.Expiry != nil && !n.Expiry.After(time.Now())
	return out
}

func (f *Fake) writeNode(w http.ResponseWriter, status int, n *hsclient.Node) {
	w.Header().Set("ETag", `"`+n.Revision+`"`)
	writeJSON(w, status, f.nodeView(n))
}

func (f *Fake) listTags(w http.ResponseWriter, r *http.Request) {
	inPolicy := f.policyTags()
	nodes := map[string][]hsclient.NodeRef{}
	only := r.URL.Query().Get("node")
	for _, n := range f.Nodes {
		if only != "" && n.ID != only {
			continue
		}
		for _, t := range n.Owner.Tags {
			nodes[t] = append(nodes[t], hsclient.NodeRef{ID: n.ID, Name: n.Name})
		}
	}
	names := map[string]bool{}
	for t := range nodes {
		names[t] = true
	}
	if only == "" {
		for t := range inPolicy {
			names[t] = true
		}
	}
	rows := []any{}
	for _, t := range sortedKeys(names) {
		refs := nodes[t]
		if refs == nil {
			refs = []hsclient.NodeRef{}
		}
		rows = append(rows, hsclient.Tag{Tag: t, InPolicy: inPolicy[t], NodeCount: len(refs), Nodes: refs})
	}
	f.page(w, r, "tags", rows)
}

// ---- auth requests ----

func (f *Fake) answerAuthRequest(w http.ResponseWriter, r *http.Request, authID, action string) {
	ar, ok := f.AuthRequests[authID]
	if !ok {
		notFound(w)
		return
	}
	switch action {
	case "reject":
		delete(f.AuthRequests, authID)
		w.WriteHeader(http.StatusNoContent)

	case "approve":
		if ar.Kind != hsclient.AuthRequestSSHCheck {
			problem(w, hsclient.CodeAuthRequestKind, "A registration is answered with register, which names the user.")
			return
		}
		delete(f.AuthRequests, authID)
		w.WriteHeader(http.StatusNoContent)

	case "register":
		if ar.Kind != hsclient.AuthRequestRegistration {
			problem(w, hsclient.CodeAuthRequestKind, "An SSH check is answered with approve or reject.")
			return
		}
		var req struct {
			UserID string `json:"userId"`
		}
		if !readBody(w, r, &req) {
			return
		}
		user := f.findUser(req.UserID)
		if user == nil {
			problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.userId", "no user has this ID"))
			return
		}
		delete(f.AuthRequests, authID)
		name := strings.ToLower(ar.Hostname)
		n := f.newNode(user, name, f.Routes[authID])
		delete(f.Routes, authID)
		n.Hostname = ar.Hostname
		n.RegisterMethod = hsclient.RegisterMethodCLI
		n.CreatedBy = &hsclient.UserRef{ID: user.ID, LoginName: user.LoginName}
		w.Header().Set("Location", v0+"/nodes/"+n.ID)
		f.writeNode(w, http.StatusCreated, n)
	}
}

// ---- keys ----

func (f *Fake) createAuthKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID      string     `json:"userId"`
		Tags        []string   `json:"tags"`
		Description string     `json:"description"`
		Reusable    bool       `json:"reusable"`
		Ephemeral   bool       `json:"ephemeral"`
		Preapproved bool       `json:"preapproved"`
		Expiry      *time.Time `json:"expiry"`
	}
	if !readBody(w, r, &req) {
		return
	}
	if (req.UserID == "") == (len(req.Tags) == 0) {
		problem(w, "owner_conflict", "Send userId or tags, not both.")
		return
	}
	if !f.checkExpiry(w, req.Expiry) {
		return
	}
	if len(req.Description) > 50 {
		problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.description", "is longer than 50"))
		return
	}
	var owner hsclient.Owner
	if req.UserID != "" {
		u := f.findUser(req.UserID)
		if u == nil {
			problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.userId", "no user has this ID"))
			return
		}
		owner = ownerOf(u, nil)
	} else {
		if !f.checkTags(w, req.Tags) {
			return
		}
		owner = ownerOf(nil, req.Tags)
	}
	now := time.Now().UTC()
	prefix := "pfx" + f.id()
	k := &hsclient.AuthKey{
		ID: f.id(), Prefix: prefix, Key: "hskey-auth-" + prefix + "-secret",
		Description: req.Description, Owner: owner, Reusable: req.Reusable, Ephemeral: req.Ephemeral,
		Preapproved: req.Preapproved, Expiry: req.Expiry, Created: &now,
	}
	f.AuthKeys = append(f.AuthKeys, k)
	w.Header().Set("Location", v0+"/auth-keys/"+k.ID)
	writeJSON(w, http.StatusCreated, f.authKeyView(k, true))
}

func (f *Fake) checkExpiry(w http.ResponseWriter, expiry *time.Time) bool {
	if expiry == nil || expiry.IsZero() {
		problem(w, hsclient.CodeExpiryRequired, "A key needs an expiry.")
		return false
	}
	if !expiry.After(time.Now()) {
		problem(w, hsclient.CodeExpiryInPast, "The expiry is in the past.")
		return false
	}
	return true
}

// checkTags refuses tags the policy does not define in tagOwners.
func (f *Fake) checkTags(w http.ResponseWriter, tags []string) bool {
	known := f.policyTags()
	var unknown []string
	for _, t := range tags {
		if !known[t] {
			unknown = append(unknown, t)
		}
	}
	if len(unknown) > 0 {
		problem(w, hsclient.CodeTagsNotPermitted, "The policy does not let the caller give these tags.",
			withDetails(map[string]any{"tags": unknown}))
		return false
	}
	return true
}

func (f *Fake) keyState(k *hsclient.APIKey) string {
	switch {
	case k.Revoked != nil:
		return hsclient.KeyStateRevoked
	case k.Expiry != nil && !k.Expiry.After(time.Now()):
		return hsclient.KeyStateExpired
	}
	return hsclient.KeyStateValid
}

func (f *Fake) apiKeyView(k *hsclient.APIKey, withSecret bool) hsclient.APIKey {
	out := *k
	out.State = f.keyState(k)
	if !withSecret {
		out.Key = ""
	}
	return out
}

func (f *Fake) authKeyView(k *hsclient.AuthKey, withSecret bool) hsclient.AuthKey {
	out := *k
	switch {
	case k.Revoked != nil:
		out.State = hsclient.KeyStateRevoked
	case k.Expiry != nil && !k.Expiry.After(time.Now()):
		out.State = hsclient.KeyStateExpired
	case k.Used && !k.Reusable:
		out.State = hsclient.KeyStateUsed
	default:
		out.State = hsclient.KeyStateValid
	}
	if !withSecret {
		out.Key = ""
	}
	return out
}

// ---- OAuth clients ----

// scopesThatNeedTags make tagged keys and nodes, so a client with one of
// them needs tags.
var scopesThatNeedTags = map[string]bool{"devices:core": true, "auth_keys": true}

func (f *Fake) createOAuthClient(w http.ResponseWriter, r *http.Request) {
	var req hsclient.CreateOAuthClientRequest
	if !readBody(w, r, &req) {
		return
	}
	if len(req.Scopes) == 0 {
		problem(w, hsclient.CodeInvalidField, "A field or parameter is not valid.", withField("body.scopes", "expected array length >= 1"))
		return
	}
	var unknown, needTags []string
	for _, s := range req.Scopes {
		if !contains(hsclient.Scopes, s) {
			unknown = append(unknown, s)
		}
		if scopesThatNeedTags[s] && len(req.Tags) == 0 {
			needTags = append(needTags, s)
		}
	}
	if len(unknown) > 0 {
		problem(w, hsclient.CodeInvalidScope, "Every scope must be one the server knows; details.scopes names the others.",
			withDetails(map[string]any{"scopes": unknown}))
		return
	}
	if len(needTags) > 0 {
		problem(w, hsclient.CodeScopeRequiresTags, "These scopes make tagged keys and nodes, so the client needs tags; details.scopes names them.",
			withDetails(map[string]any{"scopes": needTags}))
		return
	}
	if len(req.Tags) > 0 && !f.checkTags(w, req.Tags) {
		return
	}
	now := time.Now().UTC()
	id := fmt.Sprintf("%012x", f.nextID)
	f.nextID++
	tags := req.Tags
	if tags == nil {
		tags = []string{}
	}
	c := &hsclient.OAuthClient{
		ID: id, Key: "hskey-client-" + id + "-secret", Description: req.Description,
		Scopes: req.Scopes, Tags: tags, Created: &now,
	}
	f.OAuthClients = append(f.OAuthClients, c)
	w.Header().Set("Location", v0+"/oauth-clients/"+c.ID)
	writeJSON(w, http.StatusCreated, oauthView(c, true))
}

func oauthView(c *hsclient.OAuthClient, withSecret bool) hsclient.OAuthClient {
	out := *c
	out.State = hsclient.KeyStateValid
	if c.Revoked != nil {
		out.State = hsclient.KeyStateRevoked
	}
	if !withSecret {
		out.Key = ""
	}
	return out
}

// ---- policy ----

// policyETag covers the whole answer of GET /policy, like headscale's: it
// changes whenever the policy does, whoever changed it.
func (f *Fake) policyETag() string {
	h := fnv.New64a()
	h.Write([]byte(f.PolicyMode + "\x00" + f.Policy))
	return fmt.Sprintf(`"%016x"`, h.Sum64())
}

func (f *Fake) writePolicy(w http.ResponseWriter, etag bool) {
	if etag {
		w.Header().Set("ETag", f.policyETag())
	}
	p := hsclient.Policy{Policy: f.Policy, Updated: f.PolicyAt, Mode: f.PolicyMode, Path: f.PolicyPath}
	if f.PolicyMode == hsclient.PolicyModeFile || f.Policy == "" {
		p.Updated = nil
	}
	writeJSON(w, http.StatusOK, p)
}

// checkPolicy is a shallow stand-in for headscale's checks. The policy must
// be HuJSON (comments, trailing commas and "#" members are fine) and not
// empty, must not repeat a member name, and two markers force the failures
// tests need: "INVALID" a policy error, "FAILTEST" a failed test.
func (f *Fake) checkPolicy(w http.ResponseWriter, policy string) bool {
	var errs []map[string]any
	var failed []map[string]any
	add := func(msg string, line, col any) {
		errs = append(errs, map[string]any{"message": msg, "line": line, "column": col})
	}
	lineOf := func(marker string) any {
		if i := strings.Index(policy, marker); i >= 0 {
			return strings.Count(policy[:i], "\n") + 1
		}
		return nil
	}
	if strings.TrimSpace(policy) == "" {
		add("the policy is empty; {} allows everything", nil, nil)
	} else if ast, err := hujson.Parse([]byte(policy)); err != nil {
		var line, col any
		if m := hujsonPos.FindStringSubmatch(err.Error()); m != nil {
			l, _ := strconv.Atoi(m[1])
			c, _ := strconv.Atoi(m[2])
			line, col = l, c
		}
		add("syntax error: "+err.Error(), line, col)
	} else {
		stripMetadataMembers(&ast)
		ast.Standardize()
		if name, dup := duplicateMember(ast.Pack()); dup {
			add(fmt.Sprintf("duplicate object member name %q", name), lineOf(`"`+name+`"`), 1)
		}
		if strings.Contains(policy, "INVALID") {
			add(`invalid or unknown field in src=["INVALID"]`, lineOf("INVALID"), 1)
		}
		if strings.Contains(policy, "FAILTEST") {
			failed = append(failed, map[string]any{
				"kind": "acl", "index": 0, "src": "alice@", "dst": "FAILTEST:22", "user": nil,
				"want": "accept", "got": "deny", "line": lineOf("FAILTEST"), "column": 1,
			})
		}
	}
	if len(errs) == 0 && len(failed) == 0 {
		return true
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	if failed == nil {
		failed = []map[string]any{}
	}
	problem(w, hsclient.CodePolicyInvalid, "The policy is not valid. The policy in force stays.", withDetails(map[string]any{
		"policyErrors": errs, "policyErrorCount": len(errs),
		"failedTests": failed, "failedTestCount": len(failed), "testsNotRun": 0,
	}))
	return false
}

var hujsonPos = regexp.MustCompile(`line (\d+), column (\d+)`)

// policyTags returns the tags the policy in force defines in tagOwners.
func (f *Fake) policyTags() map[string]bool {
	tags := map[string]bool{}
	ast, err := hujson.Parse([]byte(f.Policy))
	if err != nil {
		return tags
	}
	ast.Standardize()
	var doc struct {
		TagOwners map[string]json.RawMessage `json:"tagOwners"`
	}
	if json.Unmarshal(ast.Pack(), &doc) == nil {
		for t := range doc.TagOwners {
			tags[t] = true
		}
	}
	return tags
}

// ---- the Tailscale-compatible API ----

var reDeviceV2 = regexp.MustCompile(`^/device/([^/]+)(/update-status)?$`)

// tsError answers in Tailscale's error shape, as /api/v2 does.
func tsError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"message": message, "status": status})
}

// handleV2 answers the /api/v2 calls Head-Control makes: reads of what API
// v0 does not report.
func (f *Fake) handleV2(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Authorization") != "Bearer "+f.APIKey || f.keyState(f.OwnKey()) != hsclient.KeyStateValid {
		tsError(w, http.StatusUnauthorized, "API token invalid")
		return
	}
	if r.Method != http.MethodGet {
		tsError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	device := func(n *hsclient.Node) hsclient.Device {
		d := f.Devices[n.ID]
		d.ID = n.ID
		if r.URL.Query().Get("fields") == "all" {
			// With every field, an unknown device still has the members.
			if d.SSHEnabled == nil {
				off := false
				d.SSHEnabled = &off
			}
			if d.Distro == nil {
				d.Distro = &hsclient.Distro{}
			}
			if d.ClientConnectivity == nil {
				d.ClientConnectivity = &hsclient.ClientConnectivity{Endpoints: []string{}, Latency: map[string]hsclient.DERPLatency{}}
			}
		} else {
			d.SSHEnabled, d.Distro, d.ClientConnectivity = nil, nil, nil
		}
		return d
	}
	switch {
	case path == "/tailnet/-/devices":
		out := make([]hsclient.Device, 0, len(f.Nodes))
		for _, n := range f.Nodes {
			out = append(out, device(n))
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": out})
	case path == "/tailnet/-/users":
		out := make([]map[string]any, 0, len(f.Users))
		for _, u := range f.Users {
			var last time.Time
			connected, count := false, 0
			for _, n := range f.Nodes {
				if n.Owner.User == nil || n.Owner.User.ID != u.ID {
					continue
				}
				count++
				connected = connected || n.ConnectedToControl
				if n.LastSeen != nil && n.LastSeen.After(last) {
					last = *n.LastSeen
				}
			}
			out = append(out, map[string]any{
				"id": u.ID, "loginName": u.Name, "displayName": u.DisplayName, "deviceCount": count,
				"lastSeen": last, "currentlyConnected": connected,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": out})
	case reDeviceV2.MatchString(path):
		m := reDeviceV2.FindStringSubmatch(path)
		var node *hsclient.Node
		for _, n := range f.Nodes {
			if n.ID == m[1] {
				node = n
			}
		}
		if node == nil {
			tsError(w, http.StatusNotFound, "no manageable device matching this ID found")
			return
		}
		switch m[2] {
		case "":
			writeJSON(w, http.StatusOK, device(node))
		default:
			status := hsclient.UpdateStatusNotUpdating
			if f.Updating[node.ID] {
				status = hsclient.UpdateStatusUpdating
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": status})
		}
	default:
		tsError(w, http.StatusNotFound, "not found")
	}
}

// ---- the legacy API ----

// handleLegacy answers the one /api/v1 call Head-Control still makes. In
// 0.29 mode it also answers /api/v1/health, the way that release did, so
// tests can show what Head-Control says about a server that is too old.
func (f *Fake) handleLegacy(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Authorization") != "Bearer "+f.APIKey {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": 16, "message": "Unauthorized", "details": []any{}})
		return
	}
	switch {
	case path == "/node/backfillips" && r.Method == http.MethodPost:
		if r.URL.Query().Get("confirmed") != "true" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": 3, "message": "not confirmed, aborting", "details": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"changes": []string{}})
	case path == "/health" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"databaseConnectivity": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"code": 5, "message": "Not Found", "details": []any{}})
	}
}

// ---- helpers ----

func (f *Fake) findUser(id string) *hsclient.User {
	for _, u := range f.Users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (f *Fake) findNode(id string) *hsclient.Node {
	for _, n := range f.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (f *Fake) findAuthKey(id string) *hsclient.AuthKey {
	for _, k := range f.AuthKeys {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func (f *Fake) findAPIKey(id string) *hsclient.APIKey {
	for _, k := range f.APIKeys {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func keep[T any](list []T, ok func(T) bool) []T {
	out := list[:0]
	for _, v := range list {
		if ok(v) {
			out = append(out, v)
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k, ok := range set {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// prefixOf is the prefix part of hskey-{kind}-{prefix}-{secret}.
func prefixOf(secret string) string {
	parts := strings.SplitN(secret, "-", 4)
	if len(parts) == 4 {
		return parts[2]
	}
	return secret
}

var (
	hostnameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]+$`)
)

func validHostname(name string) bool { return hostnameRe.MatchString(name) }

func validUsername(name string) bool {
	return usernameRe.MatchString(name) && strings.Count(name, "@") <= 1
}

// duplicateMember reports the first object member name that repeats within
// one object (case-insensitively, mirroring headscale's decoder). Real
// headscale rejects such documents; encoding/json silently keeps the last.
func duplicateMember(doc []byte) (string, bool) {
	type frame struct {
		object    bool
		expectKey bool
		names     []string
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	var stack []*frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if top != nil && top.object && top.expectKey {
			// Either a member name or the '}' that closes the object.
			if key, ok := tok.(string); ok {
				for _, seen := range top.names {
					if strings.EqualFold(seen, key) {
						return strings.ToLower(key), true
					}
				}
				top.names = append(top.names, key)
				top.expectKey = false
				continue
			}
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				stack = append(stack, &frame{object: true, expectKey: true})
				continue
			case '[':
				stack = append(stack, &frame{})
				continue
			default: // '}' or ']'
				stack = stack[:len(stack)-1]
			}
		}
		// A value (scalar or closed composite) finished: back to a key.
		if len(stack) > 0 && stack[len(stack)-1].object {
			stack[len(stack)-1].expectKey = true
		}
	}
}

// stripMetadataMembers mirrors headscale's own: object members whose name
// starts with "#" are dropped before decoding, at every level.
func stripMetadataMembers(v *hujson.Value) {
	switch val := v.Value.(type) {
	case *hujson.Object:
		kept := val.Members[:0]
		for i := range val.Members {
			name, ok := val.Members[i].Name.Value.(hujson.Literal)
			if ok && strings.HasPrefix(name.String(), "#") {
				continue
			}
			stripMetadataMembers(&val.Members[i].Value)
			kept = append(kept, val.Members[i])
		}
		val.Members = kept
	case *hujson.Array:
		for i := range val.Elements {
			stripMetadataMembers(&val.Elements[i])
		}
	}
}
