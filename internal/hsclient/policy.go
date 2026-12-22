package hsclient

import (
	"context"
	"net/http"
	"net/url"
)

// GetPolicy reads the policy in force, in both policy modes, with its mode
// and ETag. With nothing stored the policy is "" and Updated nil.
// GET /policy
func (c *Client) GetPolicy(ctx context.Context) (*Policy, error) {
	return c.policyCall(ctx, call{method: http.MethodGet, path: "/policy"})
}

// SetPolicy replaces the policy. Headscale parses it, checks it against its
// users and nodes, runs its tests, stores it and pushes it to the nodes.
//
// ifMatch is the ETag of the policy the caller edited: the write is refused
// (IsConflict) when the policy changed since. "" writes over whatever is in
// force. A policy headscale refuses is policy_invalid (see PolicyInvalid);
// in file mode the write is policy_read_only. PUT /policy
func (c *Client) SetPolicy(ctx context.Context, policy, ifMatch string) (*Policy, error) {
	return c.policyCall(ctx, call{method: http.MethodPut, path: "/policy", body: setPolicyBody{policy}, ifMatch: ifMatch})
}

// CheckPolicy runs every check of SetPolicy and stores nothing. It works in
// file mode too. A nil error means headscale accepts the policy.
// PUT /policy?dryRun=true
func (c *Client) CheckPolicy(ctx context.Context, policy string) error {
	q := url.Values{"dryRun": {"true"}}
	_, err := c.send(ctx, call{method: http.MethodPut, path: "/policy", query: q, body: setPolicyBody{policy}}, nil)
	return err
}

// ReloadPolicy makes headscale read its policy again: the file in file
// mode, the database otherwise. A policy it refuses is policy_invalid, and
// the policy in force stays. POST /policy/reload
func (c *Client) ReloadPolicy(ctx context.Context) (*Policy, error) {
	return c.policyCall(ctx, call{method: http.MethodPost, path: "/policy/reload"})
}

type setPolicyBody struct {
	Policy string `json:"policy"`
}

func (c *Client) policyCall(ctx context.Context, cl call) (*Policy, error) {
	var out Policy
	rp, err := c.send(ctx, cl, &out)
	if err != nil {
		return nil, err
	}
	out.ETag = rp.etag
	return &out, nil
}
