package hsclient_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/panagiotis1226/head-control/internal/hsclient"
)

// TestLivePolicyRules asks a real headscale 0.30 about the policy rules
// the visual editor relies on: what its forms hold back must be what
// headscale refuses, and what they offer must be what headscale takes.
// Every case is a dry run, so nothing is stored. Like TestLive it is skipped
// unless HEADSCALE_LIVE_URL and HEADSCALE_LIVE_API_KEY are set, and CI runs
// it against the headscale release this branch targets — when a new
// pre-release changes a rule, this test says which.
//
// "taken" means headscale found nothing wrong with the policy as written;
// a test of the policy that does not hold is not a refusal of its syntax.
func TestLivePolicyRules(t *testing.T) {
	base, key := os.Getenv("HEADSCALE_LIVE_URL"), os.Getenv("HEADSCALE_LIVE_API_KEY")
	if base == "" || key == "" {
		t.Skip("HEADSCALE_LIVE_URL and HEADSCALE_LIVE_API_KEY not set")
	}
	liveGap()
	c, err := hsclient.New(base, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A user with one machine, so "user@" names somebody and an address
	// names a host.
	suffix := randomHex(t, 4)
	user, err := c.CreateUser(ctx, hsclient.CreateUserRequest{Name: "rules-" + suffix})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = c.DeleteUser(context.Background(), user.ID, hsclient.DeleteUserOptions{WithNodes: true})
	})
	authID := "hskey-authreq-" + randomHex(t, 12)
	if _, err := c.CreateDebugNode(ctx, hsclient.DebugNodeRequest{AuthID: authID, Hostname: "rules-" + suffix}); err != nil {
		t.Fatalf("CreateDebugNode: %v", err)
	}
	node, err := c.RegisterAuthRequest(ctx, authID, user.ID)
	if err != nil || len(node.Addresses) == 0 {
		t.Fatalf("RegisterAuthRequest = %+v, %v", node, err)
	}
	who, ip := user.Name+"@", node.Addresses[0]

	const head = `"tagOwners": {"tag:web": ["autogroup:member"], "tag:tailsql": []}, "acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}]`
	const ssh = `"ssh": [{"action": "accept", "src": ["autogroup:member"], "dst": ["tag:web"], "users": ["root"]}]`
	test := func(src, target string) string {
		return `{` + head + `, "tests": [{"src": "` + src + `", "accept": ["` + target + `"]}]}`
	}
	sshTest := func(src, dst string) string {
		return `{` + head + `, ` + ssh + `, "sshTests": [{"src": "` + src + `", "dst": ["` + dst + `"], "deny": ["nobody"]}]}`
	}
	grant := func(dst, ip, app string) string {
		g := `{"src": ["autogroup:member"], "dst": ["` + dst + `"]`
		if ip != "" {
			g += `, "ip": ["` + ip + `"]`
		}
		return `{` + head + `, "grants": [` + g + `, "app": ` + app + `}]}`
	}
	derp := func(body string) string { return `{` + head + `, "derpMap": ` + body + `}` }
	region := func(key, regionID, nodeID int, host string) string {
		return `{"Regions": {"` + itoa(key) + `": {"RegionID": ` + itoa(regionID) + `, "RegionCode": "c", "RegionName": "n", "Nodes": [{"Name": "a", "RegionID": ` + itoa(nodeID) + `, "HostName": "` + host + `"}]}}}`
	}

	cases := []struct {
		name   string
		policy string
		// refused is a part of headscale's message when it refuses the
		// policy; "" when it takes it.
		refused string
	}{
		// tests: the source
		{"test from a user", test(who, ip+":80"), ""},
		{"test from an address", test(ip, ip+":80"), ""},
		{"test from *", test("*", ip+":80"), "names no user or host"},
		{"test from autogroup:member", test("autogroup:member", ip+":80"), "names no user or host"},
		{"test from a range", test("100.64.0.0/24", ip+":80"), "names no user or host"},
		// tests: the destination
		{"test to *:port", test(who, "*:80"), ""},
		{"test to autogroup:member", test(who, "autogroup:member:80"), ""},
		{"test without a port", test(who, "tag:web"), "tests[0]"},
		{"test to a port range", test(who, ip+":80-90"), "single port"},
		{"test to every port", test(who, ip+":*"), "single port"},
		{"test to a list of ports", test(who, ip+":80,443"), "single port"},
		{"test to a range", test(who, "100.64.0.0/24:80"), "single host"},
		{"test to autogroup:internet", test(who, "autogroup:internet:443"), "autogroup:internet"},
		{"test to autogroup:self", test(who, "autogroup:self:22"), "autogroup:self"},
		{"test to a tag no machine has", strings.Replace(test(who, "tag:empty-"+suffix+":80"), `"tagOwners": {`, `"tagOwners": {"tag:empty-`+suffix+`": [], `, 1), "no IP addresses"},
		{"test without accept or deny", `{` + head + `, "tests": [{"src": "` + who + `"}]}`, "at least one"},
		// sshTests
		{"ssh test to a tag", sshTest(who, "tag:web"), ""},
		{"ssh test to autogroup:tagged", sshTest(who, "autogroup:tagged"), ""},
		{"ssh test to autogroup:self", sshTest(who, "autogroup:self"), ""},
		{"ssh test to an address", sshTest(who, ip), ""},
		{"ssh test from autogroup:member", sshTest("autogroup:member", "tag:web"), ""},
		{"ssh test to autogroup:member", sshTest(who, "autogroup:member"), "disallowed element"},
		{"ssh test to autogroup:internet", sshTest(who, "autogroup:internet"), "disallowed element"},
		{"ssh test to a range", sshTest(who, "100.64.0.0/24"), "disallowed element"},
		{"ssh test from a range", sshTest("100.64.0.0/24", "tag:web"), "disallowed element"},
		{"ssh test without users", `{` + head + `, ` + ssh + `, "sshTests": [{"src": "` + who + `", "dst": ["tag:web"]}]}`, "no accept, deny, or check"},
		// grants: capabilities the editor fills in, and names it holds back
		{"Taildrive", grant("tag:web", "", `{"tailscale.com/cap/drive": [{"shares": ["*"], "access": "rw"}]}`), ""},
		{"peer relay", grant("tag:web", "", `{"tailscale.com/cap/relay": []}`), ""},
		{"secrets", grant("tag:web", "", `{"tailscale.com/cap/secrets": [{"action": ["get"], "secret": ["*"]}]}`), ""},
		{"TailSQL", grant("tag:tailsql", "tcp:80", `{"tailscale.com/cap/tailsql": [{"src": ["headscale"]}]}`), ""},
		{"a capability of one's own", grant("tag:web", "", `{"example.com/cap/thing": [{"a": 1}]}`), ""},
		{"an unknown tailscale.com capability", grant("tag:web", "", `{"tailscale.com/cap/nonsense": [{}]}`), "tailscale.com domain"},
		{"a capability with a scheme", grant("tag:web", "", `{"https://example.com/cap/x": [{}]}`), "{domain}/{path}"},
		{"a capability that is no list", grant("tag:web", "", `{"example.com/cap/x": "yes"}`), "wrong type"},
		{"a grant with neither ports nor capabilities", grant("tag:web", "", `{}`), "can not both be empty"},
		// user:*@domain: every user with an email at the domain
		{"a rule from user:*@domain", `{"acls": [{"action": "accept", "src": ["user:*@example.com"], "dst": ["user:*@example.com:22"]}]}`, ""},
		{"an SSH rule from user:*@domain", `{` + head + `, "ssh": [{"action": "accept", "src": ["user:*@example.com"], "dst": ["tag:web"], "users": ["root"]}]}`, ""},
		{"user:*@domain as a group member", `{"groups": {"group:a": ["user:*@example.com"]}, ` + head + `}`, "invalid group member"},
		{"user:*@domain as a tag owner", `{"tagOwners": {"tag:web": ["user:*@example.com"]}, "acls": []}`, "tagOwners"},
		{"a test from user:*@domain", test("user:*@example.com", ip+":80"), "matches no user"},
		// tagOwners: a tag nobody owns, as TailSQL needs it
		{"a tag without owners", `{` + head + `}`, ""},
		// derpMap
		{"a region of one's own", derp(region(900, 900, 900, "derp.example.com")), ""},
		{"a region removed", derp(`{"Regions": {"1": null}}`), ""},
		{"only the policy's regions, with one", derp(strings.Replace(region(900, 900, 900, "derp.example.com"), `{"Regions"`, `{"OmitDefaultRegions": true, "Regions"`, 1)), ""},
		{"a region ID below 900", derp(region(500, 500, 500, "derp.example.com")), "[900,999]"},
		{"a region under another ID", derp(region(900, 901, 900, "derp.example.com")), "doesn't match its key"},
		{"a node of another region", derp(region(900, 900, 901, "derp.example.com")), "doesn't match its region"},
		{"a region without nodes", derp(`{"Regions": {"900": {"RegionID": 900, "Nodes": []}}}`), "at least one node"},
		{"a tailscale.com host", derp(region(900, 900, 900, "derp1.tailscale.com")), "Tailscale hostname"},
		{"only the policy's regions, with none", derp(`{"OmitDefaultRegions": true}`), "no custom DERP regions"},
	}
	for _, tc := range cases {
		err := c.CheckPolicy(ctx, tc.policy)
		details, invalid := hsclient.PolicyInvalid(err)
		if err != nil && !invalid {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var messages []string
		if invalid {
			for _, e := range details.PolicyErrors {
				messages = append(messages, e.Message)
			}
		}
		all := strings.Join(messages, "; ")
		switch {
		case tc.refused == "" && len(messages) > 0:
			t.Errorf("%s: the editor offers this, but headscale refuses it: %s", tc.name, all)
		case tc.refused != "" && len(messages) == 0:
			t.Errorf("%s: the editor holds this back, but headscale takes it", tc.name)
		case tc.refused != "" && !strings.Contains(all, tc.refused):
			t.Errorf("%s: refused, but for another reason than %q: %s", tc.name, tc.refused, all)
		}
	}
}

// liveGap keeps the live tests from tripping headscale's rate limit
// together (100 requests in 10 seconds by default): each one waits out the
// window the one before it used.
func liveGap() {
	if liveRan {
		time.Sleep(11 * time.Second)
	}
	liveRan = true
}

var liveRan bool

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for ; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}
	return string(digits)
}
