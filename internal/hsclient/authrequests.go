package hsclient

import (
	"context"
	"net/http"
	"net/url"
)

// The auth ID is the secret a machine shows the person who has to answer
// for it (the code at the end of its login URL). There is no list of
// requests, and one that was answered or timed out is not_found.

// GetAuthRequest says what a machine waits for: a registration or an SSH
// check, and from which machine. GET /auth-requests/{id}
func (c *Client) GetAuthRequest(ctx context.Context, authID string) (*AuthRequest, error) {
	var out AuthRequest
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/auth-requests/" + url.PathEscape(authID)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RegisterAuthRequest answers a registration: the machine joins as a node
// of the user with this ID. An SSH check is auth_request_kind.
// POST /auth-requests/{id}/register
func (c *Client) RegisterAuthRequest(ctx context.Context, authID, userID string) (*Node, error) {
	body := struct {
		UserID string `json:"userId"`
	}{userID}
	var out Node
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/auth-requests/" + url.PathEscape(authID) + "/register", body: body}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ApproveAuthRequest approves an SSH check. A registration cannot be
// approved (auth_request_kind): it needs a user, see RegisterAuthRequest.
// POST /auth-requests/{id}/approve
func (c *Client) ApproveAuthRequest(ctx context.Context, authID string) error {
	_, err := c.send(ctx, call{method: http.MethodPost, path: "/auth-requests/" + url.PathEscape(authID) + "/approve"}, nil)
	return err
}

// RejectAuthRequest refuses a registration or an SSH check.
// POST /auth-requests/{id}/reject
func (c *Client) RejectAuthRequest(ctx context.Context, authID string) error {
	_, err := c.send(ctx, call{method: http.MethodPost, path: "/auth-requests/" + url.PathEscape(authID) + "/reject"}, nil)
	return err
}
