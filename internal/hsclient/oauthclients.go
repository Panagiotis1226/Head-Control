package hsclient

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// OAuthClient is a client of headscale's Tailscale-compatible API
// (/api/v2). It mints short-lived access tokens: Scopes limit what a token
// may do, Tags which tags a token may put on keys and nodes. Its secret also
// joins nodes in place of an auth key. Key holds the secret and is set only
// in the answer that created the client.
type OAuthClient struct {
	// ID is the client ID; it is also the middle of the secret.
	ID          string     `json:"id"`
	Key         string     `json:"key,omitempty"`
	Description string     `json:"description"`
	Scopes      []string   `json:"scopes"`
	Tags        []string   `json:"tags"`
	CreatedBy   *UserRef   `json:"createdBy"`
	Created     *time.Time `json:"created"`
	State       string     `json:"state"` // valid, revoked
	Revoked     *time.Time `json:"revoked"`
	Removal     *time.Time `json:"removal"`
}

// CreateOAuthClientRequest is the body of CreateOAuthClient. At least one
// scope is required; the scopes devices:core and auth_keys make tagged keys
// and nodes, so they need Tags.
type CreateOAuthClientRequest struct {
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes"`
	Tags        []string `json:"tags,omitempty"`
}

// Scopes lists the scopes of headscale 0.30, in the order of its API
// document. The contract test keeps this list equal to the document's.
var Scopes = []string{
	"all", "all:read",
	"auth_keys", "auth_keys:read",
	"oauth_keys", "oauth_keys:read",
	"devices:core", "devices:core:read",
	"devices:routes", "devices:routes:read",
	"devices:posture_attributes", "devices:posture_attributes:read",
	"policy_file", "policy_file:read",
	"feature_settings", "feature_settings:read",
	"users", "users:read",
}

// ListOAuthClients returns the OAuth clients in the order they were made,
// revoked ones too until the server removes them. No listed client holds
// its secret. GET /oauth-clients
func (c *Client) ListOAuthClients(ctx context.Context) ([]OAuthClient, error) {
	return list[OAuthClient](ctx, c, "/oauth-clients", "oauthClients", nil)
}

// GetOAuthClient returns one OAuth client, without its secret.
// GET /oauth-clients/{id}
func (c *Client) GetOAuthClient(ctx context.Context, id string) (*OAuthClient, error) {
	var out OAuthClient
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/oauth-clients/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateOAuthClient makes an OAuth client. The answer is the only place its
// secret (Key) ever appears. A scope headscale does not know is
// invalid_scope, a scope that needs tags without any is scope_requires_tags,
// and a tag the policy does not define is tags_not_permitted; each names the
// offenders in its details. POST /oauth-clients
func (c *Client) CreateOAuthClient(ctx context.Context, req CreateOAuthClientRequest) (*OAuthClient, error) {
	if req.Scopes == nil {
		req.Scopes = []string{}
	}
	var out OAuthClient
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/oauth-clients", body: req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeOAuthClient stops a client from minting tokens, and headscale
// refuses every token it minted from its next request on. Keys and nodes
// made with it stay. The record stays, revoked, until the server removes
// it, and repeating the call changes nothing. DELETE /oauth-clients/{id}
func (c *Client) RevokeOAuthClient(ctx context.Context, id string) error {
	_, err := c.send(ctx, call{method: http.MethodDelete, path: "/oauth-clients/" + url.PathEscape(id)}, nil)
	return err
}
