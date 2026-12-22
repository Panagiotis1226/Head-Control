package hsclient

import (
	"context"
	"net/http"
	"net/url"
)

// AuthKeyFilter narrows ListAuthKeys. With both set a key must match both.
type AuthKeyFilter struct {
	// UserID keeps the keys of one user; tagged keys never match.
	UserID string
	// Tag keeps the keys with this tag.
	Tag string
}

// ListAuthKeys returns the auth keys, revoked ones too until the server
// removes them. No listed key holds its secret. GET /auth-keys
func (c *Client) ListAuthKeys(ctx context.Context, f AuthKeyFilter) ([]AuthKey, error) {
	q := url.Values{}
	if f.UserID != "" {
		q.Set("user", f.UserID)
	}
	if f.Tag != "" {
		q.Set("tag", f.Tag)
	}
	return list[AuthKey](ctx, c, "/auth-keys", "authKeys", q)
}

// GetAuthKey returns one auth key, without its secret. GET /auth-keys/{id}
func (c *Client) GetAuthKey(ctx context.Context, id string) (*AuthKey, error) {
	var out AuthKey
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/auth-keys/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateAuthKey makes an auth key for one user or for tags. The answer is
// the only place the secret (Key) ever appears. POST /auth-keys
func (c *Client) CreateAuthKey(ctx context.Context, req CreateAuthKeyRequest) (*AuthKey, error) {
	req.Expiry = req.Expiry.UTC()
	var out AuthKey
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/auth-keys", body: req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeAuthKey stops an auth key from working at once; nodes that joined
// with it stay. The record stays, revoked, until the server removes it, and
// repeating the call changes nothing. DELETE /auth-keys/{id}
func (c *Client) RevokeAuthKey(ctx context.Context, id string) error {
	_, err := c.send(ctx, call{method: http.MethodDelete, path: "/auth-keys/" + url.PathEscape(id)}, nil)
	return err
}
