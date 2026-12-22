package hsclient

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// ListAPIKeys returns the API keys, expired and revoked ones too until the
// server removes them. No listed key holds its secret. userID, if set, keeps
// the keys owned by that user. GET /api-keys
func (c *Client) ListAPIKeys(ctx context.Context, userID string) ([]APIKey, error) {
	q := url.Values{}
	if userID != "" {
		q.Set("user", userID)
	}
	return list[APIKey](ctx, c, "/api-keys", "apiKeys", q)
}

// GetAPIKey returns one API key, without its secret. GET /api-keys/{id}
func (c *Client) GetAPIKey(ctx context.Context, id string) (*APIKey, error) {
	var out APIKey
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/api-keys/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateAPIKey makes an API key; headscale requires an expiry. The answer
// is the only place the secret (Key) ever appears. userID, if set, makes the
// key that user's. POST /api-keys
func (c *Client) CreateAPIKey(ctx context.Context, expiry time.Time, userID string) (*APIKey, error) {
	body := struct {
		Expiry string `json:"expiry"`
		UserID string `json:"userId,omitempty"`
	}{expiry.UTC().Format(time.RFC3339), userID}
	var out APIKey
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/api-keys", body: body}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeAPIKey makes headscale refuse an API key from its next request on.
// The record stays, revoked, until the server removes it, and repeating the
// call changes nothing. A key can revoke itself. DELETE /api-keys/{id}
func (c *Client) RevokeAPIKey(ctx context.Context, id string) error {
	_, err := c.send(ctx, call{method: http.MethodDelete, path: "/api-keys/" + url.PathEscape(id)}, nil)
	return err
}
