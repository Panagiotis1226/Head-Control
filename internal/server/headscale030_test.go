package server

import (
	"strings"
	"testing"
	"time"

	"github.com/panagiotis1226/head-control/internal/hsclient"
)

// Tests of what headscale 0.30 brought: its health warnings, device
// approval, node revisions, the user delete that says what it removes, and
// a clear answer for a server that is too old.

type errorOut struct {
	Error struct {
		Code            string `json:"code"`
		Message         string `json:"message"`
		HeadscaleCode   string `json:"headscaleCode"`
		HeadscaleStatus int    `json:"headscaleStatus"`
		Fields          []struct {
			Location string `json:"location"`
			Message  string `json:"message"`
		} `json:"fields"`
		Details struct {
			Nodes []hsclient.NodeRef `json:"nodes"`
		} `json:"details"`
	} `json:"error"`
	Node *hsclient.Node `json:"node"`
}

type metaOut struct {
	Headscale    HeadscaleStatus `json:"headscale"`
	Capabilities struct {
		DeviceApproval bool `json:"deviceApproval"`
	} `json:"capabilities"`
	UIAPIKeyID string `json:"uiApiKeyId"`
}

func TestMetaReportsHealthWarningsAndSettings(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Warnings = []hsclient.HealthMessage{{Code: "policy_file_invalid", Message: "The policy file is not valid; the last valid policy, or none, is in force.", Details: map[string]any{}}}
	env.fake.Config = "node:\n  device_approval: true\n"
	env.fake.Mu.Unlock()
	env.login()

	meta := decode[metaOut](t, env.do("GET", "/api/meta", nil, false))
	hs := meta.Headscale
	if !hs.Reachable || !hs.APIKeyValid || !hs.Healthy || !hs.DatabaseOK || !hs.Supported || hs.Version != "0.30.0-beta.1" {
		t.Fatalf("status of a healthy 0.30 server: %+v", hs)
	}
	if len(hs.Warnings) != 1 || hs.Warnings[0].Code != "policy_file_invalid" {
		t.Errorf("headscale's warnings must come through: %+v", hs.Warnings)
	}
	if !hs.DeviceApproval || !meta.Capabilities.DeviceApproval {
		t.Error("device approval is on in headscale's configuration and must be reported")
	}
	if meta.UIAPIKeyID != env.fake.OwnKey().ID || hs.KeyExpiry == nil {
		t.Errorf("the key in use: id %q, expiry %v", meta.UIAPIKeyID, hs.KeyExpiry)
	}
}

// Headscale 0.29 has no API v0. Head-Control says which version it found
// and what to use instead, rather than failing with 404s.
func TestMetaOnHeadscaleThatIsTooOld(t *testing.T) {
	env := newTestEnv(t, nil)
	env.fake.Mu.Lock()
	env.fake.Pre030, env.fake.Version = true, "0.29.9"
	env.fake.Mu.Unlock()
	env.login()

	hs := decode[metaOut](t, env.do("GET", "/api/meta", nil, false)).Headscale
	if !hs.Reachable || hs.Supported || hs.Version != "0.29.9" {
		t.Fatalf("status of a 0.29 server: %+v", hs)
	}
	for _, want := range []string{"0.29.9", "needs headscale 0.30", "Head-Control 0.2.x"} {
		if !strings.Contains(hs.SupportNote, want) {
			t.Errorf("the note should say %q: %s", want, hs.SupportNote)
		}
	}
	if hs.LastError != hs.SupportNote {
		t.Errorf("the banner should show the same explanation, got %q", hs.LastError)
	}
	if n := env.fake.Requests["GET /api/headscale/v0/health"]; n != 0 {
		t.Errorf("a server without API v0 should not be probed there (%d requests)", n)
	}
}

func TestMetaOnUnhealthyHeadscale(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	// A first probe while healthy learns which key is in use.
	decode[metaOut](t, env.do("GET", "/api/meta", nil, false))

	env.fake.Mu.Lock()
	env.fake.Unhealthy = true
	env.fake.Mu.Unlock()
	env.inner.health.probe(t.Context())
	hs := decode[metaOut](t, env.do("GET", "/api/meta", nil, false)).Headscale
	if !hs.Reachable || hs.Healthy || hs.DatabaseOK || !strings.Contains(hs.LastError, "database") {
		t.Fatalf("status of an unhealthy server: %+v", hs)
	}
	if !hs.APIKeyValid || hs.KeyID == "" {
		t.Errorf("an unhealthy server says nothing against the key; what was known is kept: %+v", hs)
	}
}

func TestEvaluateSupport(t *testing.T) {
	for version, want := range map[string]bool{
		"0.30.0": true, "0.30.0-beta.1": true, "v0.30.4": true,
		"0.29.9": false, "0.31.0": false, "1.0.0": false, "garbage": false,
	} {
		ok, note := evaluateSupport(version)
		if ok != want || (ok && note != "") || (!ok && note == "") {
			t.Errorf("evaluateSupport(%q) = %v, %q; want %v", version, ok, note, want)
		}
	}
}

// Node writes carry the revision the browser saw. A node that changed since
// is not written; the 409 carries the node as it is now.
func TestNodeWritesAreGuardedByRevision(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	user := env.fake.AddUser("alice")
	node := env.fake.AddNode(user, "laptop")
	loaded := node.Revision
	path := "/api/hs/nodes/" + node.ID
	type nodeOut struct {
		Node hsclient.Node `json:"node"`
	}

	renamed := decode[nodeOut](t, env.do("POST", path+"/rename", map[string]any{"newName": "web-1", "revision": loaded}, true)).Node
	if renamed.Name != "web-1" || renamed.Hostname != "laptop" || renamed.Revision == loaded {
		t.Fatalf("rename: %+v", renamed)
	}

	// Every kind of write refuses the stale revision.
	for name, call := range map[string]func() errorOut{
		"rename": func() errorOut {
			resp := env.do("POST", path+"/rename", map[string]any{"newName": "web-2", "revision": loaded}, true)
			out := decode[errorOut](t, resp)
			out.Error.HeadscaleStatus = resp.StatusCode
			return out
		},
		"expire": func() errorOut {
			resp := env.do("POST", path+"/expire", map[string]any{"mode": "never", "revision": loaded}, true)
			out := decode[errorOut](t, resp)
			out.Error.HeadscaleStatus = resp.StatusCode
			return out
		},
		"approval": func() errorOut {
			resp := env.do("POST", path+"/approval", map[string]any{"approved": false, "revision": loaded}, true)
			out := decode[errorOut](t, resp)
			out.Error.HeadscaleStatus = resp.StatusCode
			return out
		},
		"delete": func() errorOut {
			resp := env.do("DELETE", path+"?revision="+loaded, nil, true)
			out := decode[errorOut](t, resp)
			out.Error.HeadscaleStatus = resp.StatusCode
			return out
		},
	} {
		out := call()
		if out.Error.HeadscaleStatus != 409 || out.Error.Code != "conflict" || out.Node == nil || out.Node.Revision != renamed.Revision {
			t.Errorf("%s with a stale revision: %+v (node %+v); want 409 conflict with the fresh node", name, out.Error, out.Node)
		}
	}

	// Expiry: never, a time, now.
	never := decode[nodeOut](t, env.do("POST", path+"/expire", map[string]any{"mode": "never", "revision": renamed.Revision}, true)).Node
	if never.Expiry != nil {
		t.Fatalf("mode never: %+v", never.Expiry)
	}
	when := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	at := decode[nodeOut](t, env.do("POST", path+"/expire", map[string]any{"mode": "at", "expiry": when}, true)).Node
	if at.Expiry == nil || !at.Expiry.Equal(when) || at.Expired {
		t.Fatalf("mode at: %+v", at.Expiry)
	}
	now := decode[nodeOut](t, env.do("POST", path+"/expire", map[string]any{"mode": "now"}, true)).Node
	if !now.Expired {
		t.Fatalf("mode now: %+v", now)
	}

	// Headscale's own verdict on a name reaches the UI with the field.
	env.fake.AddNode(user, "taken")
	resp := env.do("POST", path+"/rename", map[string]any{"newName": "taken"}, true)
	taken := decode[errorOut](t, resp)
	if resp.StatusCode != 409 || taken.Error.Code != "name_taken" || taken.Error.HeadscaleCode != "name_taken" {
		t.Fatalf("a name another node has: status %d, %+v", resp.StatusCode, taken.Error)
	}
}

func TestNodeTagsAndApproval(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	env.fake.Mu.Lock()
	env.fake.Policy = `{"tagOwners": {"tag:web": ["autogroup:member"]}, "acls": []}`
	env.fake.Config = "node:\n  device_approval: true\n"
	env.fake.Mu.Unlock()
	user := env.fake.AddUser("alice")
	node := env.fake.AddNode(user, "laptop")
	waiting := env.fake.AddNode(user, "phone")
	env.fake.Mu.Lock()
	waiting.Approved = false
	env.fake.Mu.Unlock()
	type nodeOut struct {
		Node hsclient.Node `json:"node"`
	}

	// A tagged machine cannot be given back to a user, so "no tags" is
	// refused with an explanation before headscale is asked.
	resp := env.do("POST", "/api/hs/nodes/"+node.ID+"/tags", map[string]any{"tags": []string{}}, true)
	none := decode[errorOut](t, resp)
	if resp.StatusCode != 400 || !strings.Contains(none.Error.Message, "at least one tag") {
		t.Fatalf("no tags: status %d, %+v", resp.StatusCode, none.Error)
	}
	resp = env.do("POST", "/api/hs/nodes/"+node.ID+"/tags", map[string]any{"tags": []string{"tag:db"}}, true)
	unknown := decode[errorOut](t, resp)
	if resp.StatusCode != 422 || unknown.Error.Code != "tags_not_permitted" {
		t.Fatalf("a tag the policy does not define: status %d, %+v", resp.StatusCode, unknown.Error)
	}
	tagged := decode[nodeOut](t, env.do("POST", "/api/hs/nodes/"+node.ID+"/tags", map[string]any{"tags": []string{"tag:web"}}, true)).Node
	if tagged.Owner.User != nil || len(tagged.Owner.Tags) != 1 {
		t.Fatalf("tagging: %+v", tagged.Owner)
	}

	// Device approval: the list can be asked for who waits, the dashboard
	// counts them, and approving takes them off it.
	listed := decode[struct {
		Nodes []hsclient.Node `json:"nodes"`
	}](t, env.do("GET", "/api/hs/nodes?approved=false", nil, false))
	if len(listed.Nodes) != 1 || listed.Nodes[0].ID != waiting.ID {
		t.Fatalf("nodes that wait for approval: %+v", listed.Nodes)
	}
	overview := func() int {
		env.inner.health.probe(t.Context())
		return decode[struct {
			Nodes struct {
				PendingApproval int `json:"pendingApproval"`
			} `json:"nodes"`
		}](t, env.do("GET", "/api/overview", nil, false)).Nodes.PendingApproval
	}
	if n := overview(); n != 1 {
		t.Fatalf("the dashboard should count 1 device waiting, got %d", n)
	}
	approved := decode[nodeOut](t, env.do("POST", "/api/hs/nodes/"+waiting.ID+"/approval", map[string]any{"approved": true}, true)).Node
	if !approved.Approved || overview() != 0 {
		t.Fatalf("after approving: %+v", approved)
	}
	resp = env.do("POST", "/api/hs/nodes/"+waiting.ID+"/approval", map[string]any{}, true)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("approval without a value: got %d, want 400", resp.StatusCode)
	}
}

func TestUserUpdate(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	env.fake.AddUser("bob")
	path := "/api/hs/users/" + alice.ID
	type userOut struct {
		User hsclient.User `json:"user"`
	}

	// Only the fields that are sent change.
	up := decode[userOut](t, env.do("PATCH", path, map[string]any{"displayName": "Alice A", "email": "alice@example.com"}, true)).User
	if up.Name != "alice" || up.DisplayName != "Alice A" || up.Email != "alice@example.com" {
		t.Fatalf("update: %+v", up)
	}
	up = decode[userOut](t, env.do("PATCH", path, map[string]any{"name": "alice2", "displayName": ""}, true)).User
	if up.Name != "alice2" || up.DisplayName != "" || up.Email != "alice@example.com" {
		t.Fatalf("rename and clear: %+v", up)
	}

	resp := env.do("PATCH", path, map[string]any{"name": "bob"}, true)
	taken := decode[errorOut](t, resp)
	if resp.StatusCode != 409 || taken.Error.Code != "name_taken" {
		t.Fatalf("a name another user has: status %d, %+v", resp.StatusCode, taken.Error)
	}
	resp = env.do("PATCH", path, map[string]any{}, true)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("an empty change: got %d, want 400", resp.StatusCode)
	}

	// A user that comes from OIDC is changed at the provider.
	env.fake.Mu.Lock()
	alice.Provider = hsclient.ProviderOIDC
	env.fake.Mu.Unlock()
	resp = env.do("PATCH", path, map[string]any{"displayName": "X"}, true)
	oidc := decode[errorOut](t, resp)
	if resp.StatusCode != 409 || oidc.Error.Code != "user_managed_by_oidc" {
		t.Fatalf("an OIDC user: status %d, %+v", resp.StatusCode, oidc.Error)
	}
}

// Deleting a user: a dry run says what goes, and the delete removes exactly
// that or nothing.
func TestUserDeleteSaysWhatItRemoves(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	node := env.fake.AddNode(alice, "laptop")
	decode[struct{}](t, env.do("POST", "/api/hs/authkeys", map[string]any{"userId": alice.ID}, true))
	path := "/api/hs/users/" + alice.ID
	type plan struct {
		Deleted hsclient.DeletedUser `json:"deleted"`
		DryRun  bool                 `json:"dryRun"`
	}

	// With nodes and without withNodes: refused, and the nodes are named.
	resp := env.do("DELETE", path+"?dryRun=true", nil, true)
	has := decode[errorOut](t, resp)
	if resp.StatusCode != 409 || has.Error.Code != "user_has_nodes" || len(has.Error.Details.Nodes) != 1 || has.Error.Details.Nodes[0].ID != node.ID {
		t.Fatalf("a user with nodes: status %d, %+v", resp.StatusCode, has.Error)
	}

	dry := decode[plan](t, env.do("DELETE", path+"?dryRun=true&withNodes=true", nil, true))
	if !dry.DryRun || len(dry.Deleted.Nodes) != 1 || dry.Deleted.AuthKeyCount != 1 || dry.Deleted.Expect == "" {
		t.Fatalf("dry run: %+v", dry)
	}
	if got := decode[struct {
		Users []hsclient.User `json:"users"`
	}](t, env.do("GET", "/api/hs/users", nil, false)); len(got.Users) != 1 {
		t.Fatal("a dry run must not delete anything")
	}

	// Something changes between the dry run and the delete: nothing is removed.
	env.fake.AddNode(alice, "phone")
	resp = env.do("DELETE", path+"?withNodes=true&expect="+dry.Deleted.Expect, nil, true)
	changed := decode[errorOut](t, resp)
	if resp.StatusCode != 409 || changed.Error.Code != "user_changed" {
		t.Fatalf("a delete after the user changed: status %d, %+v", resp.StatusCode, changed.Error)
	}

	dry = decode[plan](t, env.do("DELETE", path+"?dryRun=true&withNodes=true", nil, true))
	done := decode[plan](t, env.do("DELETE", path+"?withNodes=true&expect="+dry.Deleted.Expect, nil, true))
	if done.DryRun || len(done.Deleted.Nodes) != 2 || done.Deleted.AuthKeyCount != 1 {
		t.Fatalf("delete: %+v", done)
	}
	left := decode[struct {
		Nodes []hsclient.Node `json:"nodes"`
	}](t, env.do("GET", "/api/hs/nodes", nil, false))
	if len(left.Nodes) != 0 {
		t.Fatalf("the user's nodes should be gone: %+v", left.Nodes)
	}
}

// Headscale's rate limit is passed on as what it is, with the wait, and not
// as a generic failure or a login problem.
func TestRateLimitIsPassedOn(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	env.fake.Mu.Lock()
	env.fake.RateLimited, env.fake.RetryAfter = 1, 30 // too long for the client's own retry
	env.fake.Mu.Unlock()

	resp := env.do("GET", "/api/hs/users", nil, false)
	out := decode[errorOut](t, resp)
	if resp.StatusCode != 429 || out.Error.Code != "headscale_rate_limited" || resp.Header.Get("Retry-After") != "30" {
		t.Fatalf("status %d, Retry-After %q, %+v", resp.StatusCode, resp.Header.Get("Retry-After"), out.Error)
	}
	// A short wait is absorbed: the client retries once on its own.
	env.fake.Mu.Lock()
	env.fake.RateLimited, env.fake.RetryAfter = 1, 1
	env.fake.Mu.Unlock()
	resp = env.do("GET", "/api/hs/users", nil, false)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("a short rate-limit wait should be retried, got %d", resp.StatusCode)
	}
}

func TestOverviewCountsOnlyKeysThatWork(t *testing.T) {
	env := newTestEnv(t, nil)
	env.login()
	alice := env.fake.AddUser("alice")
	type created struct {
		AuthKey hsclient.AuthKey `json:"authKey"`
	}
	keep := decode[created](t, env.do("POST", "/api/hs/authkeys", map[string]any{"userId": alice.ID}, true))
	gone := decode[created](t, env.do("POST", "/api/hs/authkeys", map[string]any{"userId": alice.ID}, true))
	env.do("DELETE", "/api/hs/authkeys/"+gone.AuthKey.ID, nil, true).Body.Close()

	ov := decode[struct {
		AuthKeys struct {
			Active       int `json:"active"`
			ExpiringSoon int `json:"expiringSoon"`
		} `json:"authKeys"`
		APIKeys struct {
			Total int `json:"total"`
		} `json:"apiKeys"`
	}](t, env.do("GET", "/api/overview", nil, false))
	if ov.AuthKeys.Active != 1 || ov.AuthKeys.ExpiringSoon != 1 || ov.APIKeys.Total != 1 {
		t.Fatalf("overview with one valid (%s) and one revoked auth key: %+v", keep.AuthKey.ID, ov)
	}
}
