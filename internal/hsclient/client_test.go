package hsclient_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/hsclient/hstest"
)

const testKey = "hskey-api-testpfx-secret"

func newClientAndFake(t *testing.T) (*hsclient.Client, *hstest.Fake) {
	t.Helper()
	fake := hstest.New(testKey)
	t.Cleanup(fake.Close)
	c, err := hsclient.New(fake.URL(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	return c, fake
}

// A list follows nextPageToken until the server stops sending one, and asks
// for the largest page so a normal tailnet is one request.
func TestListsFollowPages(t *testing.T) {
	c, fake := newClientAndFake(t)
	for i := 0; i < 7; i++ {
		fake.AddUser(fmt.Sprintf("user%d", i))
	}
	ctx := context.Background()

	users, err := c.ListUsers(ctx, hsclient.UserFilter{})
	if err != nil || len(users) != 7 {
		t.Fatalf("ListUsers = %d users, %v", len(users), err)
	}
	if n := fake.Requests["GET /api/headscale/v0/users"]; n != 1 {
		t.Errorf("7 users took %d requests, want 1 (the client should ask for the largest page)", n)
	}

	fake.Mu.Lock()
	fake.MaxPage = 3
	fake.Requests = map[string]int{}
	fake.Mu.Unlock()
	users, err = c.ListUsers(ctx, hsclient.UserFilter{})
	if err != nil || len(users) != 7 {
		t.Fatalf("paged ListUsers = %d users, %v", len(users), err)
	}
	for i, u := range users {
		if want := fmt.Sprintf("user%d", i); u.Name != want {
			t.Errorf("users[%d] = %q, want %q (pages out of order or repeated)", i, u.Name, want)
		}
	}
	if n := fake.Requests["GET /api/headscale/v0/users"]; n != 3 {
		t.Errorf("7 users in pages of 3 took %d requests, want 3", n)
	}

	// An empty list is an empty slice, never nil: it reaches the browser as [].
	nodes, err := c.ListNodes(ctx, hsclient.NodeFilter{})
	if err != nil || nodes == nil || len(nodes) != 0 {
		t.Errorf("ListNodes on an empty server = %#v, %v", nodes, err)
	}
}

func TestListFilters(t *testing.T) {
	c, fake := newClientAndFake(t)
	alice, bob := fake.AddUser("alice"), fake.AddUser("bob")
	fake.AddNode(alice, "a1")
	pending := fake.AddNode(bob, "b1")
	fake.AddNode(nil, "tagged")
	fake.Mu.Lock()
	pending.Approved = false
	fake.Mu.Unlock()
	ctx := context.Background()

	no := false
	for _, tc := range []struct {
		name   string
		filter hsclient.NodeFilter
		want   string
	}{
		{"by user", hsclient.NodeFilter{UserID: alice.ID}, "a1"},
		{"by tag", hsclient.NodeFilter{Tag: "tag:seed"}, "tagged"},
		{"not approved", hsclient.NodeFilter{Approved: &no}, "b1"},
	} {
		nodes, err := c.ListNodes(ctx, tc.filter)
		if err != nil || len(nodes) != 1 || nodes[0].Name != tc.want {
			t.Errorf("%s: got %+v, %v; want only %s", tc.name, nodes, err, tc.want)
		}
	}
}

// A healthy server reports its warnings; an unhealthy one answers 503 and
// the reasons come out of the problem.
func TestHealth(t *testing.T) {
	c, fake := newClientAndFake(t)
	ctx := context.Background()

	fake.Mu.Lock()
	fake.Warnings = []hsclient.HealthMessage{{Code: "policy_file_invalid", Message: "The policy file was refused.", Details: map[string]any{}}}
	fake.Mu.Unlock()
	h, err := c.Health(ctx)
	if err != nil || !h.Healthy || len(h.Warnings) != 1 || h.Warnings[0].Code != "policy_file_invalid" {
		t.Fatalf("Health = %+v, %v", h, err)
	}

	fake.Mu.Lock()
	fake.Unhealthy = true
	fake.Mu.Unlock()
	_, err = c.Health(ctx)
	he, ok := hsclient.AsError(err)
	if !ok || he.Code != hsclient.CodeUnhealthy || he.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("an unhealthy server: got %v", err)
	}
	if reasons := hsclient.UnhealthyReasons(err); len(reasons) != 1 || reasons[0].Code != "database_unreachable" {
		t.Errorf("UnhealthyReasons = %+v", reasons)
	}
}

// Me names the credential by ID, which is what revoking a key takes.
func TestMeNamesTheKeyInUse(t *testing.T) {
	c, fake := newClientAndFake(t)
	me, err := c.Me(context.Background())
	if err != nil || me.Credential == nil {
		t.Fatalf("Me = %+v, %v", me, err)
	}
	if me.Credential.ID != fake.OwnKey().ID || me.Credential.Prefix != "testpfx" {
		t.Errorf("Me credential = %+v, want id %s prefix testpfx", me.Credential, fake.OwnKey().ID)
	}

	// Once the key is revoked, headscale refuses it from the next request.
	if err := c.RevokeAPIKey(context.Background(), me.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Me(context.Background()); !hsclient.IsUnauthenticated(err) {
		t.Errorf("after revoking its own key: want unauthenticated, got %v", err)
	}
}

func TestUnauthenticatedDetection(t *testing.T) {
	fake := hstest.New("right-key")
	defer fake.Close()
	c, _ := hsclient.New(fake.URL(), "wrong-key")
	_, err := c.ListUsers(context.Background(), hsclient.UserFilter{})
	if !hsclient.IsUnauthenticated(err) {
		t.Fatalf("expected IsUnauthenticated, got %v", err)
	}
}

// The version comes from API v0. A server without that API is headscale
// 0.29 or older; its version is still read, so the caller can name it.
func TestServerVersion(t *testing.T) {
	c, fake := newClientAndFake(t)
	ctx := context.Background()
	if v, err := c.ServerVersion(ctx); err != nil || v != "0.30.0-beta.1" {
		t.Fatalf("version = %q, %v", v, err)
	}

	fake.Mu.Lock()
	fake.Pre030, fake.Version = true, "0.29.9"
	fake.Mu.Unlock()
	if v, err := c.ServerVersion(ctx); err != nil || v != "0.29.9" {
		t.Fatalf("version of a 0.29 server = %q, %v", v, err)
	}
	if _, err := c.Health(ctx); !hsclient.IsNotFound(err) {
		t.Errorf("API v0 on a 0.29 server: want not found, got %v", err)
	}

	fake.Close()
	if _, err := c.ServerVersion(ctx); err == nil {
		t.Error("a server that is down should be an error")
	}
}

// Policy: file mode refuses writes but still checks, and a reload reads the
// file again.
func TestPolicyFileMode(t *testing.T) {
	c, fake := newClientAndFake(t)
	ctx := context.Background()
	path := t.TempDir() + "/policy.hujson"
	fake.Mu.Lock()
	fake.PolicyMode, fake.PolicyPath = hsclient.PolicyModeFile, path
	fake.Mu.Unlock()

	p, err := c.GetPolicy(ctx)
	if err != nil || p.Mode != hsclient.PolicyModeFile || p.Path != path || p.Updated != nil {
		t.Fatalf("GetPolicy = %+v, %v", p, err)
	}
	if _, err := c.SetPolicy(ctx, `{}`, ""); !hsclient.IsPolicyReadOnly(err) {
		t.Fatalf("a write in file mode: want policy_read_only, got %v", err)
	}
	if err := c.CheckPolicy(ctx, `{}`); err != nil {
		t.Errorf("a dry run must work in file mode: %v", err)
	}
	if _, err := c.ReloadPolicy(ctx); !hsclient.IsCode(err, hsclient.CodePolicyInvalid) {
		t.Errorf("a reload without a file: want policy_invalid, got %v", err)
	}
}

func TestPolicyInvalidDetails(t *testing.T) {
	c, _ := newClientAndFake(t)
	err := c.CheckPolicy(context.Background(), "{\n  // a comment\n  \"acls\": [{\"action\": \"accept\", \"src\": [\"INVALID\"], \"dst\": [\"FAILTEST:22\"]}],\n}")
	d, ok := hsclient.PolicyInvalid(err)
	if !ok {
		t.Fatalf("want policy_invalid, got %v", err)
	}
	if d.PolicyErrorCount != 1 || len(d.PolicyErrors) != 1 || d.PolicyErrors[0].Line == nil || *d.PolicyErrors[0].Line != 3 {
		t.Errorf("policy errors = %+v", d.PolicyErrors)
	}
	if d.FailedTestCount != 1 || len(d.FailedTests) != 1 || d.FailedTests[0].Want != "accept" || d.FailedTests[0].Got != "deny" {
		t.Errorf("failed tests = %+v", d.FailedTests)
	}
	if _, ok := hsclient.PolicyInvalid(nil); ok {
		t.Error("nil is not a policy_invalid problem")
	}
}

// SSH checks are approved; registrations are not.
func TestAuthRequestKinds(t *testing.T) {
	c, fake := newClientAndFake(t)
	ctx := context.Background()
	u := fake.AddUser("alice")
	a, b := fake.AddNode(u, "a"), fake.AddNode(u, "b")
	fake.AddSSHCheck("hskey-authreq-ssh", a, b)
	fake.AddAuthRequest("hskey-authreq-reg", "Laptop")

	got, err := c.GetAuthRequest(ctx, "hskey-authreq-ssh")
	if err != nil || got.Kind != hsclient.AuthRequestSSHCheck || got.Source == nil || got.Source.Name != "a" || got.Destination.Name != "b" {
		t.Fatalf("GetAuthRequest = %+v, %v", got, err)
	}
	if _, err := c.RegisterAuthRequest(ctx, "hskey-authreq-ssh", u.ID); !hsclient.IsCode(err, hsclient.CodeAuthRequestKind) {
		t.Errorf("registering an SSH check: want auth_request_kind, got %v", err)
	}
	if err := c.ApproveAuthRequest(ctx, "hskey-authreq-ssh"); err != nil {
		t.Fatal(err)
	}
	if err := c.RejectAuthRequest(ctx, "hskey-authreq-ssh"); !hsclient.IsNotFound(err) {
		t.Errorf("an answered request: want not found, got %v", err)
	}
	if err := c.RejectAuthRequest(ctx, "hskey-authreq-reg"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetAuthRequest(ctx, "hskey-authreq-reg"); !hsclient.IsNotFound(err) {
		t.Errorf("a rejected request: want not found, got %v", err)
	}
}

func TestLegacyBackfill(t *testing.T) {
	c, fake := newClientAndFake(t)
	if _, err := c.BackfillNodeIPs(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if fake.Requests["POST /api/v1/node/backfillips"] != 1 {
		t.Errorf("backfill should go to /api/v1, got %v", fake.Requests)
	}
	_, err := c.BackfillNodeIPs(context.Background(), false)
	he, ok := hsclient.AsError(err)
	if !ok || he.HTTPStatus != http.StatusBadRequest || he.Message() != "not confirmed, aborting" {
		t.Errorf("an unconfirmed backfill: got %v", err)
	}
}
