package hsclient

import (
	"context"
	"net/http"
	"net/url"
)

// UserFilter narrows ListUsers. Both fields are optional exact matches.
type UserFilter struct {
	Name  string
	Email string
}

// ListUsers returns the users, in ID order. GET /users
func (c *Client) ListUsers(ctx context.Context, f UserFilter) ([]User, error) {
	q := url.Values{}
	if f.Name != "" {
		q.Set("name", f.Name)
	}
	if f.Email != "" {
		q.Set("email", f.Email)
	}
	return list[User](ctx, c, "/users", "users", q)
}

// GetUser returns one user. GET /users/{id}
func (c *Client) GetUser(ctx context.Context, id string) (*User, error) {
	var out User
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/users/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateUser creates a user. POST /users
func (c *Client) CreateUser(ctx context.Context, req CreateUserRequest) (*User, error) {
	var out User
	if _, err := c.send(ctx, call{method: http.MethodPost, path: "/users", body: req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateUser changes the fields of up that are set. A user that comes from
// OIDC cannot be changed (user_managed_by_oidc). PATCH /users/{id}
func (c *Client) UpdateUser(ctx context.Context, id string, up UserUpdate) (*User, error) {
	var out User
	if _, err := c.send(ctx, call{method: http.MethodPatch, path: "/users/" + url.PathEscape(id), body: up}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteUserOptions selects what DeleteUser does.
type DeleteUserOptions struct {
	// WithNodes deletes the nodes the user owns too. Without it a user that
	// has nodes is refused with user_has_nodes.
	WithNodes bool
	// DryRun answers what the delete would remove and removes nothing.
	DryRun bool
	// Expect is the Expect of a dry run: the delete is refused with
	// user_changed when a node or key of the user came or went since.
	Expect string
}

// DeleteUser removes a user with the auth keys and API keys it owns, in one
// step that cannot be undone. DELETE /users/{id}
func (c *Client) DeleteUser(ctx context.Context, id string, opts DeleteUserOptions) (*DeletedUser, error) {
	q := url.Values{}
	if opts.WithNodes {
		q.Set("withNodes", "true")
	}
	if opts.DryRun {
		q.Set("dryRun", "true")
	}
	if opts.Expect != "" {
		q.Set("expect", opts.Expect)
	}
	var out DeletedUser
	if _, err := c.send(ctx, call{method: http.MethodDelete, path: "/users/" + url.PathEscape(id), query: q}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
