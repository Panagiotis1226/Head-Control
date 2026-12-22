package hsclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

// The contract tests pin the client to headscale's own description of its
// API. When headscale publishes a new pre-release, replace the document
// under testdata/ and fix what these tests report.

type specParam struct {
	Name string `yaml:"name"`
	In   string `yaml:"in"`
}

type specSchema struct {
	Ref        string                `yaml:"$ref"`
	Required   []string              `yaml:"required"`
	Properties map[string]specSchema `yaml:"properties"`
}

type specOp struct {
	OperationID string      `yaml:"operationId"`
	Parameters  []specParam `yaml:"parameters"`
	RequestBody struct {
		Content map[string]struct {
			Schema specSchema `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"requestBody"`
	Responses map[string]yaml.Node `yaml:"responses"`
}

type spec struct {
	OpenAPI    string                       `yaml:"openapi"`
	Paths      map[string]map[string]specOp `yaml:"paths"`
	Components struct {
		Schemas map[string]specSchema `yaml:"schemas"`
	} `yaml:"components"`
}

// loadSpec reads the one pinned API document.
func loadSpec(t *testing.T) *spec {
	t.Helper()
	files, err := filepath.Glob("../../testdata/headscale-v0.30.0-*.yaml")
	if err != nil || len(files) != 1 {
		t.Fatalf("expected exactly one pinned API document under testdata/, found %v (err %v)", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("reading pinned API document: %v", err)
	}
	var s spec
	if err := yaml.Unmarshal(raw, &s); err != nil {
		t.Fatalf("parsing pinned API document: %v", err)
	}
	if !strings.HasPrefix(s.OpenAPI, "3.") {
		t.Fatalf("expected an OpenAPI 3 document, got %q", s.OpenAPI)
	}
	return &s
}

var httpMethods = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}

// operations returns the document's operations keyed "METHOD /path".
func (s *spec) operations() map[string]specOp {
	ops := map[string]specOp{}
	for path, methods := range s.Paths {
		for method, op := range methods {
			if httpMethods[method] {
				ops[strings.ToUpper(method)+" "+path] = op
			}
		}
	}
	return ops
}

func (s *spec) schema(sc specSchema) specSchema {
	if name, ok := strings.CutPrefix(sc.Ref, "#/components/schemas/"); ok {
		return s.Components.Schemas[name]
	}
	return sc
}

// match finds the operation a request belongs to: same method, same number
// of path segments, and every segment equal or a {template}.
func match(ops map[string]specOp, method, path string) (string, bool) {
	got := strings.Split(path, "/")
	for key := range ops {
		m, tmpl, _ := strings.Cut(key, " ")
		if m != method {
			continue
		}
		want := strings.Split(tmpl, "/")
		if len(want) != len(got) {
			continue
		}
		ok := true
		for i := range want {
			if want[i] != got[i] && !strings.HasPrefix(want[i], "{") {
				ok = false
				break
			}
		}
		if ok {
			return key, true
		}
	}
	return "", false
}

type recorded struct {
	method, path string
	query        []string
	bodyKeys     []string
	hasBody      bool
	ifMatch      bool
}

// recorder is a server that notes every request and answers something each
// client method can decode.
func recorder(t *testing.T) (*Client, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{method: r.Method, path: r.URL.Path, ifMatch: r.Header.Get("If-Match") != ""}
		for k := range r.URL.Query() {
			rec.query = append(rec.query, k)
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) > 0 {
			rec.hasBody = true
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(body, &obj); err != nil {
				t.Errorf("%s %s: body is not a JSON object: %v", r.Method, r.URL.Path, err)
			}
			for k := range obj {
				rec.bodyKeys = append(rec.bodyKeys, k)
			}
		}
		mu.Lock()
		reqs = append(reqs, rec)
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/config"):
			w.Header().Set("Content-Type", "application/yaml")
			io.WriteString(w, "policy:\n  mode: database\n")
		case r.Method == http.MethodDelete && !strings.Contains(r.URL.Path, "/users/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"abc"`)
			io.WriteString(w, `{"version":"v0.30.0"}`)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "hskey-api-prefix-secret")
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), reqs...)
	}
}

// callEverything calls every method of the client that reaches headscale.
func callEverything(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()
	yes, name, when := true, "n", time.Now().Add(time.Hour)
	steps := map[string]func() error{
		"ListNodes": func() error {
			_, err := c.ListNodes(ctx, NodeFilter{UserID: "1", Tag: "tag:a", Approved: &yes})
			return err
		},
		"GetNode":    func() error { _, err := c.GetNode(ctx, "1"); return err },
		"DeleteNode": func() error { return c.DeleteNode(ctx, "1", "rev") },
		"UpdateNode": func() error {
			_, err := c.UpdateNode(ctx, "1", "rev", NodeUpdate{Name: &name, Expiry: &when})
			return err
		},
		"UpdateNode never": func() error { _, err := c.UpdateNode(ctx, "1", "", NodeUpdate{NoExpiry: true}); return err },
		"ExpireNode":       func() error { _, err := c.ExpireNode(ctx, "1", "rev"); return err },
		"SetNodeTags":      func() error { _, err := c.SetNodeTags(ctx, "1", "rev", []string{"tag:a"}); return err },
		"SetNodeRoutes":    func() error { _, err := c.SetNodeRoutes(ctx, "1", "rev", nil); return err },
		"SetNodeApproval":  func() error { _, err := c.SetNodeApproval(ctx, "1", "rev", true); return err },
		"UpdateNodeClient": func() error { _, err := c.UpdateNodeClient(ctx, "1"); return err },
		"CreateDebugNode": func() error {
			_, err := c.CreateDebugNode(ctx, DebugNodeRequest{AuthID: "a", Hostname: "h"})
			return err
		},
		"ListUsers": func() error { _, err := c.ListUsers(ctx, UserFilter{Name: "a", Email: "a@b"}); return err },
		"GetUser":   func() error { _, err := c.GetUser(ctx, "1"); return err },
		"CreateUser": func() error {
			_, err := c.CreateUser(ctx, CreateUserRequest{Name: "a", DisplayName: "A", Email: "a@b", ProfilePicURL: "https://x"})
			return err
		},
		"UpdateUser": func() error {
			_, err := c.UpdateUser(ctx, "1", UserUpdate{Name: &name, DisplayName: &name, Email: &name, ProfilePicURL: &name})
			return err
		},
		"DeleteUser": func() error {
			_, err := c.DeleteUser(ctx, "1", DeleteUserOptions{WithNodes: true, DryRun: true, Expect: "0123456789abcdef"})
			return err
		},
		"ListAuthKeys": func() error { _, err := c.ListAuthKeys(ctx, AuthKeyFilter{UserID: "1", Tag: "tag:a"}); return err },
		"GetAuthKey":   func() error { _, err := c.GetAuthKey(ctx, "1"); return err },
		"CreateAuthKey": func() error {
			_, err := c.CreateAuthKey(ctx, CreateAuthKeyRequest{UserID: "1", Tags: []string{"tag:a"}, Description: "d", Reusable: true, Ephemeral: true, Preapproved: true, Expiry: when})
			return err
		},
		"RevokeAuthKey":    func() error { return c.RevokeAuthKey(ctx, "1") },
		"ListAPIKeys":      func() error { _, err := c.ListAPIKeys(ctx, "1"); return err },
		"GetAPIKey":        func() error { _, err := c.GetAPIKey(ctx, "1"); return err },
		"CreateAPIKey":     func() error { _, err := c.CreateAPIKey(ctx, when, "1"); return err },
		"RevokeAPIKey":     func() error { return c.RevokeAPIKey(ctx, "1") },
		"ListOAuthClients": func() error { _, err := c.ListOAuthClients(ctx); return err },
		"GetOAuthClient":   func() error { _, err := c.GetOAuthClient(ctx, "abc"); return err },
		"CreateOAuthClient": func() error {
			_, err := c.CreateOAuthClient(ctx, CreateOAuthClientRequest{Description: "d", Scopes: []string{"auth_keys"}, Tags: []string{"tag:a"}})
			return err
		},
		"RevokeOAuthClient":   func() error { return c.RevokeOAuthClient(ctx, "abc") },
		"GetAuthRequest":      func() error { _, err := c.GetAuthRequest(ctx, "abc"); return err },
		"RegisterAuthRequest": func() error { _, err := c.RegisterAuthRequest(ctx, "abc", "1"); return err },
		"ApproveAuthRequest":  func() error { return c.ApproveAuthRequest(ctx, "abc") },
		"RejectAuthRequest":   func() error { return c.RejectAuthRequest(ctx, "abc") },
		"GetPolicy":           func() error { _, err := c.GetPolicy(ctx); return err },
		"SetPolicy":           func() error { _, err := c.SetPolicy(ctx, "{}", `"abc"`); return err },
		"CheckPolicy":         func() error { return c.CheckPolicy(ctx, "{}") },
		"ReloadPolicy":        func() error { _, err := c.ReloadPolicy(ctx); return err },
		"Health":              func() error { _, err := c.Health(ctx); return err },
		"Me":                  func() error { _, err := c.Me(ctx); return err },
		"Version":             func() error { _, err := c.Version(ctx); return err },
		"Config":              func() error { _, err := c.Config(ctx, false); return err },
		"ListTags":            func() error { _, err := c.ListTags(ctx, "1"); return err },
		"BackfillNodeIPs":     func() error { _, err := c.BackfillNodeIPs(ctx, true); return err },
		"ListDevices":         func() error { _, err := c.ListDevices(ctx); return err },
		"GetDevice":           func() error { _, err := c.GetDevice(ctx, "7"); return err },
		"DeviceUpdateStatus":  func() error { _, err := c.DeviceUpdateStatus(ctx, "7"); return err },
		"ListTailnetUsers":    func() error { _, err := c.ListTailnetUsers(ctx); return err },
	}
	for name, step := range steps {
		if err := step(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Every exported method that takes a context reaches headscale, so each
	// needs a step above; ServerVersion is Version plus a fallback.
	stepped := map[string]bool{"ServerVersion": true}
	for name := range steps {
		method, _, _ := strings.Cut(name, " ")
		stepped[method] = true
	}
	ct := reflect.TypeOf(c)
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	for i := 0; i < ct.NumMethod(); i++ {
		m := ct.Method(i)
		if m.Type.NumIn() > 1 && m.Type.In(1) == ctxType && !stepped[m.Name] {
			t.Errorf("client method %s is not exercised by the contract test", m.Name)
		}
	}
}

// TestContractRequests drives every client method and checks what it sends
// against the pinned document: the operation exists, its query parameters
// and body members are ones the operation knows, and If-Match is only sent
// where it is read.
func TestContractRequests(t *testing.T) {
	s := loadSpec(t)
	ops := s.operations()
	c, requests := recorder(t)
	callEverything(t, c)

	sent := map[string]bool{}
	legacy := map[string]bool{}
	tailscale := map[string]bool{}
	for _, r := range requests() {
		if strings.HasPrefix(r.path, apiV1+"/") {
			legacy[r.method+" "+r.path] = true
			continue
		}
		// The pinned document describes API v0. The /api/v2 calls are held
		// to the list in TailscaleOperations here, and to the real server by
		// the live scenario.
		if strings.HasPrefix(r.path, apiV2+"/") {
			if r.method != http.MethodGet {
				t.Errorf("client sent %s %s: writes go to API v0, which guards them", r.method, r.path)
			}
			tailscale[r.method+" "+strings.Replace(r.path, "/device/7", "/device/{id}", 1)] = true
			continue
		}
		key, ok := match(ops, r.method, r.path)
		if !ok {
			t.Errorf("client sent %s %s, which the pinned document does not have", r.method, r.path)
			continue
		}
		sent[key] = true
		op := ops[key]

		params := map[string]string{}
		for _, p := range op.Parameters {
			params[p.Name] = p.In
		}
		for _, q := range r.query {
			if params[q] != "query" {
				t.Errorf("%s: client sent query parameter %q, which the operation does not have", key, q)
			}
		}
		if r.ifMatch && params["If-Match"] != "header" {
			t.Errorf("%s: client sent If-Match, which the operation does not read", key)
		}

		body, takesBody := op.RequestBody.Content["application/json"]
		if r.hasBody && !takesBody {
			t.Errorf("%s: client sent a JSON body, which the operation does not take", key)
			continue
		}
		props := s.schema(body.Schema).Properties
		for _, k := range r.bodyKeys {
			if _, ok := props[k]; !ok {
				t.Errorf("%s: client sent body member %q, which the operation does not have", key, k)
			}
		}
	}

	covered := map[string]bool{}
	for _, op := range CoveredOperations() {
		if covered[op] {
			t.Errorf("operation declared covered twice: %s", op)
		}
		covered[op] = true
		if !sent[op] {
			t.Errorf("declared covered but never sent by the client: %s", op)
		}
	}
	for op := range sent {
		if !covered[op] {
			t.Errorf("sent by the client but not declared in CoveredOperations: %s", op)
		}
	}

	wantLegacy := map[string]bool{}
	for _, op := range LegacyOperations() {
		wantLegacy[op] = true
	}
	if !reflect.DeepEqual(legacy, wantLegacy) {
		t.Errorf("calls to the legacy API: sent %v, declared %v", keys(legacy), keys(wantLegacy))
	}
	wantTailscale := map[string]bool{}
	for _, op := range TailscaleOperations() {
		wantTailscale[op] = true
	}
	if !reflect.DeepEqual(tailscale, wantTailscale) {
		t.Errorf("calls to /api/v2: sent %v, declared %v", keys(tailscale), keys(wantTailscale))
	}
}

// TestContractAccountsForEveryOperation fails when headscale adds or removes
// an operation and nobody decided what Head-Control does about it.
func TestContractAccountsForEveryOperation(t *testing.T) {
	ops := loadSpec(t).operations()
	known := map[string]bool{}
	for _, op := range CoveredOperations() {
		known[op] = true
	}
	for op, why := range UnusedOperations() {
		if known[op] {
			t.Errorf("operation is both covered and unused: %s", op)
		}
		if why == "" {
			t.Errorf("unused operation without a reason: %s", op)
		}
		known[op] = true
	}
	var missing, gone []string
	for op := range ops {
		if !known[op] {
			missing = append(missing, op)
		}
	}
	for op := range known {
		if _, ok := ops[op]; !ok {
			gone = append(gone, op)
		}
	}
	sort.Strings(missing)
	sort.Strings(gone)
	if len(missing) > 0 {
		t.Errorf("operations of the pinned document that are neither covered nor listed as unused:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(gone) > 0 {
		t.Errorf("operations the client knows that the pinned document does not have:\n  %s", strings.Join(gone, "\n  "))
	}
}

// TestContractTypes compares the client's types with the document's schemas:
// every member a type reads or writes must exist, and every member the
// document requires must be read, unless it is listed here as left out on
// purpose. A member headscale adds, renames or removes fails this test.
func TestContractTypes(t *testing.T) {
	s := loadSpec(t)
	for _, tc := range []struct {
		schema string
		typ    any
		// local names members of the Go type that are not in the schema.
		local []string
		// skipped names required members the Go type leaves out on purpose.
		skipped []string
	}{
		{schema: "Node", typ: Node{}},
		{schema: "UserOrTags", typ: Owner{}},
		{schema: "Owner", typ: Owner{}},
		{schema: "OwnerUser", typ: OwnerUser{}},
		{schema: "UserReference", typ: UserRef{}},
		{schema: "NodeReference", typ: NodeRef{}},
		{schema: "SSHCheckNodeReference", typ: NodeRef{}},
		{schema: "User", typ: User{}},
		{schema: "AuthKey", typ: AuthKey{}, local: []string{"key"}},
		{schema: "CreatedAuthKey", typ: AuthKey{}},
		{schema: "APIKey", typ: APIKey{}, local: []string{"key"}},
		{schema: "CreatedAPIKey", typ: APIKey{}},
		{schema: "Policy", typ: Policy{}, local: []string{"etag"}},
		{schema: "Health", typ: Health{}},
		{schema: "HealthMessage", typ: HealthMessage{}},
		{schema: "VersionInfo", typ: VersionInfo{}},
		{schema: "Me", typ: Me{}},
		{schema: "Credential", typ: Credential{}, skipped: []string{"client"}},
		{schema: "AuthRequest", typ: AuthRequest{}},
		{schema: "Tag", typ: Tag{}},
		{schema: "DeletedUser", typ: DeletedUser{}},
		{schema: "FieldError", typ: FieldError{}},
		{schema: "ProblemObject", typ: ProblemObject{}},
		{schema: "PolicyInvalidDetails", typ: PolicyInvalidDetails{}},
		{schema: "PolicyError", typ: PolicyError{}},
		{schema: "FailedTest", typ: FailedTest{}},
		{schema: "CreateUserBody", typ: CreateUserRequest{}},
		{schema: "UpdateUserBody", typ: UserUpdate{}},
		{schema: "CreateAuthKeyBody", typ: CreateAuthKeyRequest{}},
		{schema: "CreateDebugNodeBody", typ: DebugNodeRequest{}},
		{schema: "OAuthClient", typ: OAuthClient{}, local: []string{"key"}},
		{schema: "CreatedOAuthClient", typ: OAuthClient{}},
		{schema: "CreateOAuthClientBody", typ: CreateOAuthClientRequest{}},
	} {
		sc, ok := s.Components.Schemas[tc.schema]
		if !ok {
			t.Errorf("schema %s is gone from the pinned document", tc.schema)
			continue
		}
		local, skipped := toSet(tc.local), toSet(tc.skipped)
		have := map[string]bool{}
		rt := reflect.TypeOf(tc.typ)
		for i := 0; i < rt.NumField(); i++ {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			have[name] = true
			if _, ok := sc.Properties[name]; !ok && !local[name] {
				t.Errorf("%s.%s (%s) is not a member of schema %s", rt.Name(), rt.Field(i).Name, name, tc.schema)
			}
		}
		for _, req := range sc.Required {
			if !have[req] && !skipped[req] {
				t.Errorf("schema %s requires %q, which %s does not read", tc.schema, req, rt.Name())
			}
		}
	}

	// The problem document: the members parseError reads.
	problem := s.Components.Schemas["Problem"]
	for _, m := range []string{"code", "title", "detail", "errors", "details", "object", "requestId", "status"} {
		if _, ok := problem.Properties[m]; !ok {
			t.Errorf("schema Problem has no member %q", m)
		}
	}
	// The problem codes Head-Control acts on must still exist.
	codes := map[string]bool{}
	var enum struct {
		Enum []string `yaml:"enum"`
	}
	raw, _ := os.ReadFile(mustGlob(t))
	var doc struct {
		Components struct {
			Schemas map[string]yaml.Node `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	node := doc.Components.Schemas["ProblemCode"]
	if err := node.Decode(&enum); err != nil {
		t.Fatal(err)
	}
	for _, c := range enum.Enum {
		codes[c] = true
	}
	// The scopes offered in the UI are exactly the ones headscale knows.
	var scopes struct {
		Enum []string `yaml:"enum"`
	}
	scopeNode := doc.Components.Schemas["Scope"]
	if err := scopeNode.Decode(&scopes); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(scopes.Enum, Scopes) {
		t.Errorf("scopes of the pinned document:\n  %v\nScopes:\n  %v", scopes.Enum, Scopes)
	}
	for _, c := range []string{
		CodeAuthRequestKind, CodeEmailTaken, CodeExpiryInPast, CodeExpiryRequired, CodeForbidden,
		CodeInternal, CodeInvalidField, CodeInvalidRequest, CodeNameTaken, CodeNotFound,
		CodePolicyInvalid, CodePolicyReadOnly, CodePreconditionFailed, CodeRateLimited,
		CodeRegistrationRefused, CodeTagsNotPermitted, CodeUnauthorized, CodeUnhealthy,
		CodeUpdateRefused, CodeUserChanged, CodeUserHasNodes, CodeUserManagedByOIDC,
		CodeInvalidScope, CodeScopeRequiresTags,
	} {
		if !codes[c] {
			t.Errorf("problem code %q is gone from the pinned document", c)
		}
	}
}

func mustGlob(t *testing.T) string {
	t.Helper()
	files, _ := filepath.Glob("../../testdata/headscale-v0.30.0-*.yaml")
	if len(files) != 1 {
		t.Fatalf("expected one pinned API document, found %v", files)
	}
	return files[0]
}

func toSet(list []string) map[string]bool {
	set := map[string]bool{}
	for _, v := range list {
		set[v] = true
	}
	return set
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestAPIKeyPrefix covers both key formats headscale has used.
func TestAPIKeyPrefix(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"hskey-api-abc123-supersecret", "abc123"},
		// Real secrets contain hyphens.
		{"hskey-api-Gbt557qdConN-dFnbCoodBtx2iz5-qftV9twhIZichV2dhXUnR", "Gbt557qdConN"},
		{"oldprefix.oldsecret", "oldprefix"},
		{"garbage", ""},
	} {
		c := &Client{apiKey: tc.key}
		if got := c.APIKeyPrefix(); got != tc.want {
			t.Errorf("APIKeyPrefix(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
}
