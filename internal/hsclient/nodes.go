package hsclient

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// NodeFilter narrows ListNodes. The zero value lists every node.
type NodeFilter struct {
	// UserID keeps the nodes of one user; tagged nodes never match.
	UserID string
	// Tag keeps the nodes with this tag.
	Tag string
	// Approved keeps the nodes with this approval.
	Approved *bool
}

// ListNodes returns the nodes, in ID order. GET /nodes
func (c *Client) ListNodes(ctx context.Context, f NodeFilter) ([]Node, error) {
	q := url.Values{}
	if f.UserID != "" {
		q.Set("user", f.UserID)
	}
	if f.Tag != "" {
		q.Set("tag", f.Tag)
	}
	if f.Approved != nil {
		q.Set("approved", strconv.FormatBool(*f.Approved))
	}
	return list[Node](ctx, c, "/nodes", "nodes", q)
}

// GetNode returns one node. GET /nodes/{id}
func (c *Client) GetNode(ctx context.Context, id string) (*Node, error) {
	var out Node
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/nodes/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Every write of a node takes the revision the caller last saw. With it the
// write is refused (IsConflict) when the node changed since; with "" it is
// applied to whatever the node holds.

// DeleteNode removes a node; it must register again to come back.
// DELETE /nodes/{id}
func (c *Client) DeleteNode(ctx context.Context, id, revision string) error {
	_, err := c.send(ctx, call{method: http.MethodDelete, path: "/nodes/" + url.PathEscape(id), ifMatch: etagOf(revision)}, nil)
	return err
}

// NodeUpdate changes a node's name, its key expiry, or both; both change or
// neither does.
type NodeUpdate struct {
	// Name, if set, is the new name in the tailnet.
	Name *string
	// Expiry, if set, is when the node key expires.
	Expiry *time.Time
	// NoExpiry turns key expiry off. It excludes Expiry.
	NoExpiry bool
}

// UpdateNode renames a node or changes its key expiry. PATCH /nodes/{id}
func (c *Client) UpdateNode(ctx context.Context, id, revision string, up NodeUpdate) (*Node, error) {
	// JSON Merge Patch: a member that is absent is left alone, and
	// "expiry": null means no expiry.
	body := map[string]any{}
	if up.Name != nil {
		body["name"] = *up.Name
	}
	switch {
	case up.NoExpiry:
		body["expiry"] = nil
	case up.Expiry != nil:
		body["expiry"] = up.Expiry.UTC().Format(time.RFC3339)
	}
	return c.nodeWrite(ctx, http.MethodPatch, "/nodes/"+url.PathEscape(id), revision, body)
}

// ExpireNode ends the node's key now, so it must log in again.
// POST /nodes/{id}/expire
func (c *Client) ExpireNode(ctx context.Context, id, revision string) (*Node, error) {
	return c.nodeWrite(ctx, http.MethodPost, "/nodes/"+url.PathEscape(id)+"/expire", revision, nil)
}

// SetNodeTags replaces the node's tags. A node of a user becomes a tagged
// node, and the API cannot undo that. PUT /nodes/{id}/tags
func (c *Client) SetNodeTags(ctx context.Context, id, revision string, tags []string) (*Node, error) {
	if tags == nil {
		tags = []string{}
	}
	body := struct {
		Tags []string `json:"tags"`
	}{tags}
	return c.nodeWrite(ctx, http.MethodPut, "/nodes/"+url.PathEscape(id)+"/tags", revision, body)
}

// SetNodeRoutes replaces the node's enabled routes: pass the whole list, and
// an empty one to revoke all. One exit prefix approves both.
// PUT /nodes/{id}/routes
func (c *Client) SetNodeRoutes(ctx context.Context, id, revision string, routes []string) (*Node, error) {
	if routes == nil {
		routes = []string{}
	}
	body := struct {
		Routes []string `json:"routes"`
	}{routes}
	return c.nodeWrite(ctx, http.MethodPut, "/nodes/"+url.PathEscape(id)+"/routes", revision, body)
}

// SetNodeApproval approves a node or takes its approval away. Approval only
// matters when headscale runs with node.device_approval.
// PUT /nodes/{id}/approval
func (c *Client) SetNodeApproval(ctx context.Context, id, revision string, approved bool) (*Node, error) {
	body := struct {
		Approved bool `json:"approved"`
	}{approved}
	return c.nodeWrite(ctx, http.MethodPut, "/nodes/"+url.PathEscape(id)+"/approval", revision, body)
}

// UpdateNodeClient asks the node to update its Tailscale client. It answers
// once the node started, not when it is done; a node that does not start is
// update_refused. POST /nodes/{id}/update-client
func (c *Client) UpdateNodeClient(ctx context.Context, id string) (*Node, error) {
	return c.nodeWrite(ctx, http.MethodPost, "/nodes/"+url.PathEscape(id)+"/update-client", "", nil)
}

func (c *Client) nodeWrite(ctx context.Context, method, path, revision string, body any) (*Node, error) {
	var out Node
	if _, err := c.send(ctx, call{method: method, path: path, body: body, ifMatch: etagOf(revision)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// BackfillNodeIPs assigns missing IPv4/IPv6 addresses after a change of the
// prefixes. Without confirmed the server refuses the call; there is no dry
// run.
//
// Legacy: API v0 has no form of this call, so it goes to /api/v1, which
// headscale removes in 0.33. POST /api/v1/node/backfillips
func (c *Client) BackfillNodeIPs(ctx context.Context, confirmed bool) ([]string, error) {
	q := url.Values{}
	if confirmed {
		q.Set("confirmed", "true")
	}
	var out struct {
		Changes []string `json:"changes"`
	}
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/node/backfillips", query: q, legacy: true}, &out); err != nil {
		return nil, err
	}
	return out.Changes, nil
}

// CreateDebugNode is a test tool: it makes an auth request, a registration
// of a made-up machine, which RegisterAuthRequest then turns into a node.
// POST /debug/nodes
func (c *Client) CreateDebugNode(ctx context.Context, req DebugNodeRequest) (*AuthRequest, error) {
	if req.Routes == nil {
		req.Routes = []string{}
	}
	var out AuthRequest
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/debug/nodes", body: req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
