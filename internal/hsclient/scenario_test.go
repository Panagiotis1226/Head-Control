package hsclient_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/hsclient/hstest"
)

// The scenario below walks through everything Head-Control does with
// headscale. It runs against the fake in every test run, and against a real
// headscale 0.30 when one is given, so the fake cannot drift from the real
// server without a test noticing.

// TestScenarioFake runs the scenario against the in-memory fake.
func TestScenarioFake(t *testing.T) {
	fake := hstest.New("hskey-api-testpfx-secret")
	defer fake.Close()
	scenario(t, fake.URL(), "hskey-api-testpfx-secret")
}

// TestLive runs the scenario against a real headscale 0.30. It is skipped
// unless HEADSCALE_LIVE_URL and HEADSCALE_LIVE_API_KEY are set; CI sets them
// for the headscale container of the smoke test. It creates what it needs
// under random names and removes it again, but it does replace the policy,
// so point it at a throwaway server only.
func TestLive(t *testing.T) {
	base, key := os.Getenv("HEADSCALE_LIVE_URL"), os.Getenv("HEADSCALE_LIVE_API_KEY")
	if base == "" || key == "" {
		t.Skip("HEADSCALE_LIVE_URL and HEADSCALE_LIVE_API_KEY not set")
	}
	liveGap()
	scenario(t, base, key)
}

func scenario(t *testing.T, base, key string) {
	t.Helper()
	c, err := hsclient.New(base, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	suffix := randomHex(t, 4)

	// --- server ---
	ver, err := c.ServerVersion(ctx)
	if err != nil || !strings.HasPrefix(ver, "0.30.") {
		t.Fatalf("ServerVersion = %q, %v; want 0.30.x", ver, err)
	}
	health, err := c.Health(ctx)
	if err != nil || !health.Healthy || !health.DatabaseConnectivity {
		t.Fatalf("Health = %+v, %v", health, err)
	}
	me, err := c.Me(ctx)
	if err != nil || me.Credential == nil || me.Credential.ID == "" {
		t.Fatalf("Me = %+v, %v", me, err)
	}
	if me.Credential.Prefix != c.APIKeyPrefix() {
		t.Errorf("Me says prefix %q, the key says %q", me.Credential.Prefix, c.APIKeyPrefix())
	}
	cfg, err := c.Config(ctx, false)
	if err != nil || !strings.Contains(cfg, "policy:") {
		t.Fatalf("Config: %v\n%s", err, cfg)
	}
	bad, _ := hsclient.New(base, "hskey-api-wrong-wrong")
	if _, err := bad.Health(ctx); !hsclient.IsUnauthenticated(err) {
		t.Errorf("a wrong key: want unauthenticated, got %v", err)
	}

	// --- users ---
	user, err := c.CreateUser(ctx, hsclient.CreateUserRequest{Name: "live-" + suffix, DisplayName: "Live Test"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = c.DeleteUser(context.Background(), user.ID, hsclient.DeleteUserOptions{WithNodes: true})
	})
	if _, err := c.CreateUser(ctx, hsclient.CreateUserRequest{Name: user.Name}); !hsclient.IsCode(err, hsclient.CodeNameTaken) {
		t.Errorf("a second user of the same name: want name_taken, got %v", err)
	}
	email := "live-" + suffix + "@example.com"
	if up, err := c.UpdateUser(ctx, user.ID, hsclient.UserUpdate{Email: &email}); err != nil || up.Email != email || up.DisplayName != "Live Test" {
		t.Errorf("UpdateUser = %+v, %v", up, err)
	}
	if got, err := c.GetUser(ctx, user.ID); err != nil || got.Name != user.Name {
		t.Errorf("GetUser = %+v, %v", got, err)
	}
	if list, err := c.ListUsers(ctx, hsclient.UserFilter{Name: user.Name}); err != nil || len(list) != 1 {
		t.Errorf("ListUsers by name = %d users, %v", len(list), err)
	}
	if _, err := c.GetUser(ctx, "999999"); !hsclient.IsNotFound(err) {
		t.Errorf("a user that does not exist: want not found, got %v", err)
	}
	// A name may start with a digit (new in 0.30); the "New user" form allows it.
	if digit, err := c.CreateUser(ctx, hsclient.CreateUserRequest{Name: "7live-" + suffix}); err != nil {
		t.Errorf("a user name that starts with a digit: %v", err)
	} else if _, err := c.DeleteUser(ctx, digit.ID, hsclient.DeleteUserOptions{}); err != nil {
		t.Errorf("deleting the user again: %v", err)
	}

	// --- policy ---
	before, err := c.GetPolicy(ctx)
	if err != nil || before.ETag == "" || before.Mode != hsclient.PolicyModeDatabase {
		t.Fatalf("GetPolicy = %+v, %v (the live server must run in database mode)", before, err)
	}
	const policy = `{
  // written by TestLive
  "tagOwners": {"tag:live": ["autogroup:member"]},
  "acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}],
}`
	stored, err := c.SetPolicy(ctx, policy, before.ETag)
	if err != nil || stored.Policy != policy || stored.Updated == nil || stored.ETag == "" || stored.ETag == before.ETag {
		details, _ := hsclient.PolicyInvalid(err)
		t.Fatalf("SetPolicy = %+v, %v %+v", stored, err, details)
	}
	if _, err := c.SetPolicy(ctx, policy, before.ETag); !hsclient.IsConflict(err) {
		t.Errorf("a write with a stale ETag: want a conflict, got %v", err)
	}
	if err := c.CheckPolicy(ctx, policy); err != nil {
		t.Errorf("CheckPolicy of a valid policy: %v", err)
	}
	err = c.CheckPolicy(ctx, "{\n  \"acls\": [\n    {\"action\": \"accept\", \"src\": [\"nobody@\"], \"dst\": [\"*:*\"]},\n  ],\n")
	if details, ok := hsclient.PolicyInvalid(err); !ok || len(details.PolicyErrors) == 0 {
		t.Errorf("CheckPolicy of a broken policy: want policy_invalid with errors, got %v", err)
	} else if details.PolicyErrors[0].Line == nil {
		t.Errorf("a syntax error should carry a line: %+v", details.PolicyErrors[0])
	}
	if again, err := c.GetPolicy(ctx); err != nil || again.ETag != stored.ETag {
		t.Errorf("a dry run must not change the policy: %+v, %v", again, err)
	}
	if reloaded, err := c.ReloadPolicy(ctx); err != nil || reloaded.Policy != policy {
		t.Errorf("ReloadPolicy = %+v, %v", reloaded, err)
	}

	// --- auth keys ---
	if _, err := c.CreateAuthKey(ctx, hsclient.CreateAuthKeyRequest{UserID: user.ID, Expiry: time.Now().Add(-time.Hour)}); !hsclient.IsCode(err, hsclient.CodeExpiryInPast) {
		t.Errorf("an auth key that already expired: want expiry_in_past, got %v", err)
	}
	ak, err := c.CreateAuthKey(ctx, hsclient.CreateAuthKeyRequest{
		UserID: user.ID, Description: "live " + suffix, Reusable: true, Expiry: time.Now().Add(time.Hour),
	})
	if err != nil || ak.Key == "" || ak.State != hsclient.KeyStateValid || ak.Owner.User == nil || ak.Owner.User.ID != user.ID {
		t.Fatalf("CreateAuthKey = %+v, %v", ak, err)
	}
	tagged, err := c.CreateAuthKey(ctx, hsclient.CreateAuthKeyRequest{Tags: []string{"tag:live"}, Expiry: time.Now().Add(time.Hour)})
	if err != nil || tagged.Owner.User != nil || len(tagged.Owner.Tags) != 1 {
		t.Fatalf("CreateAuthKey for a tag = %+v, %v", tagged, err)
	}
	if list, err := c.ListAuthKeys(ctx, hsclient.AuthKeyFilter{UserID: user.ID}); err != nil || len(list) != 1 || list[0].Key != "" {
		t.Errorf("ListAuthKeys of the user = %+v, %v", list, err)
	}
	for _, id := range []string{ak.ID, tagged.ID} {
		if err := c.RevokeAuthKey(ctx, id); err != nil {
			t.Errorf("RevokeAuthKey: %v", err)
		}
	}
	if got, err := c.GetAuthKey(ctx, ak.ID); err != nil || got.State != hsclient.KeyStateRevoked || got.Revoked == nil {
		t.Errorf("a revoked auth key = %+v, %v", got, err)
	}

	// --- API keys ---
	apiKey, err := c.CreateAPIKey(ctx, time.Now().Add(time.Hour), "")
	if err != nil || apiKey.Key == "" || apiKey.State != hsclient.KeyStateValid {
		t.Fatalf("CreateAPIKey = %+v, %v", apiKey, err)
	}
	if list, err := c.ListAPIKeys(ctx, ""); err != nil || len(list) < 2 {
		t.Errorf("ListAPIKeys = %d keys, %v", len(list), err)
	}
	if err := c.RevokeAPIKey(ctx, apiKey.ID); err != nil {
		t.Errorf("RevokeAPIKey: %v", err)
	}
	if got, err := c.GetAPIKey(ctx, apiKey.ID); err != nil || got.State != hsclient.KeyStateRevoked {
		t.Errorf("a revoked API key = %+v, %v", got, err)
	}

	// --- OAuth clients ---
	if _, err := c.CreateOAuthClient(ctx, hsclient.CreateOAuthClientRequest{Scopes: []string{"nope"}}); !hsclient.IsCode(err, hsclient.CodeInvalidScope) {
		t.Errorf("a scope that does not exist: want invalid_scope, got %v", err)
	} else if got := hsclient.DetailStrings(err, "scopes"); len(got) != 1 || got[0] != "nope" {
		t.Errorf("invalid_scope should name the scopes, got %v", got)
	}
	if _, err := c.CreateOAuthClient(ctx, hsclient.CreateOAuthClientRequest{Scopes: []string{"devices:core", "users:read"}}); !hsclient.IsCode(err, hsclient.CodeScopeRequiresTags) {
		t.Errorf("devices:core without tags: want scope_requires_tags, got %v", err)
	} else if got := hsclient.DetailStrings(err, "scopes"); len(got) != 1 || got[0] != "devices:core" {
		t.Errorf("scope_requires_tags should name the scopes, got %v", got)
	}
	if _, err := c.CreateOAuthClient(ctx, hsclient.CreateOAuthClientRequest{Scopes: []string{"auth_keys"}, Tags: []string{"tag:unknown"}}); !hsclient.IsCode(err, hsclient.CodeTagsNotPermitted) {
		t.Errorf("a client for a tag the policy lacks: want tags_not_permitted, got %v", err)
	}
	oc, err := c.CreateOAuthClient(ctx, hsclient.CreateOAuthClientRequest{
		Description: "live " + suffix, Scopes: []string{"auth_keys", "devices:core:read"}, Tags: []string{"tag:live"},
	})
	if err != nil || oc.State != hsclient.KeyStateValid || !strings.HasPrefix(oc.Key, "hskey-client-"+oc.ID+"-") || len(oc.Tags) != 1 {
		t.Fatalf("CreateOAuthClient = %+v, %v", oc, err)
	}
	readOnly, err := c.CreateOAuthClient(ctx, hsclient.CreateOAuthClientRequest{Scopes: []string{"policy_file:read"}})
	if err != nil || readOnly.Tags == nil || len(readOnly.Tags) != 0 {
		t.Fatalf("CreateOAuthClient without tags = %+v, %v", readOnly, err)
	}
	listed, err := c.ListOAuthClients(ctx)
	if err != nil {
		t.Fatalf("ListOAuthClients: %v", err)
	}
	found := 0
	for _, x := range listed {
		if x.Key != "" {
			t.Errorf("a listed OAuth client holds a secret: %s", x.ID)
		}
		if x.ID == oc.ID || x.ID == readOnly.ID {
			found++
		}
	}
	if found != 2 {
		t.Errorf("ListOAuthClients should hold both new clients, found %d of %d", found, len(listed))
	}
	for _, id := range []string{oc.ID, readOnly.ID, oc.ID} { // revoking twice changes nothing
		if err := c.RevokeOAuthClient(ctx, id); err != nil {
			t.Errorf("RevokeOAuthClient: %v", err)
		}
	}
	if got, err := c.GetOAuthClient(ctx, oc.ID); err != nil || got.State != hsclient.KeyStateRevoked || got.Revoked == nil || got.Key != "" {
		t.Errorf("a revoked OAuth client = %+v, %v", got, err)
	}
	if _, err := c.GetOAuthClient(ctx, "doesnotexist"); !hsclient.IsNotFound(err) {
		t.Errorf("an OAuth client that does not exist: want not found, got %v", err)
	}

	// --- registration and nodes ---
	authID := "hskey-authreq-" + randomHex(t, 12)
	req, err := c.CreateDebugNode(ctx, hsclient.DebugNodeRequest{AuthID: authID, Hostname: "live-" + suffix, Routes: []string{"10.99.0.0/24", "0.0.0.0/0"}})
	if err != nil || req.Kind != hsclient.AuthRequestRegistration {
		t.Fatalf("CreateDebugNode = %+v, %v", req, err)
	}
	if got, err := c.GetAuthRequest(ctx, authID); err != nil || got.Hostname != "live-"+suffix {
		t.Errorf("GetAuthRequest = %+v, %v", got, err)
	}
	if err := c.ApproveAuthRequest(ctx, authID); !hsclient.IsCode(err, hsclient.CodeAuthRequestKind) {
		t.Errorf("approving a registration: want auth_request_kind, got %v", err)
	}
	node, err := c.RegisterAuthRequest(ctx, authID, user.ID)
	if err != nil || node.Owner.User == nil || node.Owner.User.ID != user.ID || node.Revision == "" {
		t.Fatalf("RegisterAuthRequest = %+v, %v", node, err)
	}
	if _, err := c.GetAuthRequest(ctx, authID); !hsclient.IsNotFound(err) {
		t.Errorf("an answered auth request: want not found, got %v", err)
	}
	if list, err := c.ListNodes(ctx, hsclient.NodeFilter{UserID: user.ID}); err != nil || len(list) != 1 {
		t.Errorf("ListNodes of the user = %d nodes, %v", len(list), err)
	}

	// --- what only /api/v2 reports about the node and its user ---
	devices, err := c.ListDevices(ctx)
	var device *hsclient.Device
	for i := range devices {
		if devices[i].ID == node.ID {
			device = &devices[i]
		}
	}
	if err != nil || device == nil {
		t.Fatalf("ListDevices: the node is not among %d devices, %v", len(devices), err)
	}
	// A made-up node reports nothing, but with fields=all the members are there.
	if device.SSHEnabled == nil || device.Distro == nil || device.ClientConnectivity == nil || device.ClientConnectivity.Endpoints == nil {
		t.Errorf("ListDevices with every field: %+v", device)
	}
	if one, err := c.GetDevice(ctx, node.ID); err != nil || one.ID != node.ID || one.ClientConnectivity == nil {
		t.Errorf("GetDevice = %+v, %v", one, err)
	}
	if _, err := c.GetDevice(ctx, "999999"); !hsclient.IsNotFound(err) {
		t.Errorf("a device that does not exist: want not found, got %v", err)
	}
	if status, err := c.DeviceUpdateStatus(ctx, node.ID); err != nil || status != hsclient.UpdateStatusNotUpdating {
		t.Errorf("DeviceUpdateStatus = %q, %v", status, err)
	}
	tailnetUsers, err := c.ListTailnetUsers(ctx)
	seen := false
	for _, u := range tailnetUsers {
		if u.ID == user.ID {
			seen = true
			if u.DeviceCount != 1 || u.CurrentlyConnected {
				t.Errorf("ListTailnetUsers: the user: %+v", u)
			}
		}
	}
	if err != nil || !seen {
		t.Errorf("ListTailnetUsers: the user is not among %d users, %v", len(tailnetUsers), err)
	}
	if _, err := bad.ListDevices(ctx); !hsclient.IsUnauthenticated(err) {
		t.Errorf("/api/v2 with a wrong key: want unauthenticated, got %v", err)
	}

	first := node.Revision
	name := "renamed-" + suffix
	node, err = c.UpdateNode(ctx, node.ID, first, hsclient.NodeUpdate{Name: &name})
	if err != nil || node.Name != name || node.Hostname != "live-"+suffix || node.Revision == first {
		t.Fatalf("UpdateNode = %+v, %v", node, err)
	}
	if _, err := c.UpdateNode(ctx, node.ID, first, hsclient.NodeUpdate{NoExpiry: true}); !hsclient.IsConflict(err) {
		t.Errorf("a write with a stale revision: want a conflict, got %v", err)
	}
	if node, err = c.UpdateNode(ctx, node.ID, node.Revision, hsclient.NodeUpdate{NoExpiry: true}); err != nil || node.Expiry != nil {
		t.Fatalf("UpdateNode to no expiry = %+v, %v", node, err)
	}
	when := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	if node, err = c.UpdateNode(ctx, node.ID, "", hsclient.NodeUpdate{Expiry: &when}); err != nil || node.Expiry == nil || !node.Expiry.Equal(when) {
		t.Fatalf("UpdateNode to an expiry = %+v, %v", node, err)
	}
	if node, err = c.SetNodeRoutes(ctx, node.ID, node.Revision, []string{"10.99.0.0/24", "0.0.0.0/0"}); err != nil || len(node.EnabledRoutes) != 3 {
		t.Fatalf("SetNodeRoutes = %v, %v (one exit prefix should enable both)", node.EnabledRoutes, err)
	}
	if node, err = c.SetNodeApproval(ctx, node.ID, node.Revision, true); err != nil || !node.Approved {
		t.Fatalf("SetNodeApproval = %+v, %v", node, err)
	}
	if _, err := c.SetNodeTags(ctx, node.ID, node.Revision, []string{"tag:unknown"}); !hsclient.IsCode(err, hsclient.CodeTagsNotPermitted) {
		t.Errorf("a tag the policy does not have: want tags_not_permitted, got %v", err)
	} else if tags := hsclient.DetailStrings(err, "tags"); len(tags) != 1 || tags[0] != "tag:unknown" {
		t.Errorf("tags_not_permitted should name the tags, got %v", tags)
	}
	if _, err := c.DeleteUser(ctx, user.ID, hsclient.DeleteUserOptions{DryRun: true}); !hsclient.IsCode(err, hsclient.CodeUserHasNodes) {
		t.Errorf("deleting a user with nodes: want user_has_nodes, got %v", err)
	} else if nodes := hsclient.DetailNodes(err); len(nodes) != 1 || nodes[0].ID != node.ID {
		t.Errorf("user_has_nodes should name the nodes, got %v", nodes)
	}
	if node, err = c.SetNodeTags(ctx, node.ID, node.Revision, []string{"tag:live"}); err != nil || node.Owner.User != nil || len(node.Owner.Tags) != 1 {
		t.Fatalf("SetNodeTags = %+v, %v", node, err)
	}
	if tags, err := c.ListTags(ctx, node.ID); err != nil || len(tags) != 1 || tags[0].Tag != "tag:live" || !tags[0].InPolicy {
		t.Errorf("ListTags of the node = %+v, %v", tags, err)
	}
	if _, err := c.UpdateNodeClient(ctx, node.ID); !hsclient.IsCode(err, hsclient.CodeUpdateRefused) {
		t.Errorf("updating the client of a made-up node: want update_refused, got %v", err)
	}
	if node, err = c.ExpireNode(ctx, node.ID, node.Revision); err != nil || !node.Expired {
		t.Fatalf("ExpireNode = %+v, %v", node, err)
	}
	if got, err := c.GetNode(ctx, node.ID); err != nil || got.Revision != node.Revision {
		t.Errorf("GetNode = %+v, %v", got, err)
	}
	if err := c.DeleteNode(ctx, node.ID, node.Revision); err != nil {
		t.Errorf("DeleteNode: %v", err)
	}
	if _, err := c.GetNode(ctx, node.ID); !hsclient.IsNotFound(err) {
		t.Errorf("a deleted node: want not found, got %v", err)
	}

	// --- deleting the user: dry run, then the delete it described ---
	plan, err := c.DeleteUser(ctx, user.ID, hsclient.DeleteUserOptions{DryRun: true})
	if err != nil || plan.Expect == "" || plan.AuthKeyCount != 1 {
		t.Fatalf("DeleteUser dry run = %+v, %v", plan, err)
	}
	if got, err := c.GetUser(ctx, user.ID); err != nil || got.ID != user.ID {
		t.Fatalf("a dry run must not delete the user: %v", err)
	}
	if done, err := c.DeleteUser(ctx, user.ID, hsclient.DeleteUserOptions{Expect: plan.Expect}); err != nil || done.AuthKeyCount != 1 {
		t.Fatalf("DeleteUser = %+v, %v", done, err)
	}
	if _, err := c.GetUser(ctx, user.ID); !hsclient.IsNotFound(err) {
		t.Errorf("a deleted user: want not found, got %v", err)
	}
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
