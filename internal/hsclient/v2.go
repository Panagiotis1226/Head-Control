package hsclient

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Headscale 0.30 also serves part of Tailscale's API, at /api/v2, in
// Tailscale's own shapes. Head-Control speaks headscale's API v0 for
// everything v0 can do: v0 guards writes with revisions and explains a
// refusal. The calls in this file are the ones for what only /api/v2
// reports: what a device says about itself and its network, the progress
// of a client update, and when a user was last seen.
//
// An API key works on /api/v2 as it does on v0. Errors come in Tailscale's
// form, {"message": …}, which Error.Message carries.

// Device is what /api/v2 reports about a node beyond API v0's Node. ID is
// the node's ID in API v0.
type Device struct {
	ID string `json:"id"`
	// SSHEnabled says the device runs Tailscale SSH; nil when unknown.
	SSHEnabled *bool `json:"sshEnabled"`
	// BlocksIncomingConnections is "shields up": the device takes no
	// connections from the tailnet.
	BlocksIncomingConnections bool                `json:"blocksIncomingConnections"`
	KeyExpiryDisabled         bool                `json:"keyExpiryDisabled"`
	Distro                    *Distro             `json:"distro"`
	ClientConnectivity        *ClientConnectivity `json:"clientConnectivity"`
}

// Distro is the Linux distribution (or OS release) a device reports; all
// empty when it reports none.
type Distro struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	CodeName string `json:"codeName"`
}

// ClientConnectivity is what a device found out about its own network.
type ClientConnectivity struct {
	// Endpoints are the addresses (ip:port) peers can try to reach the
	// device at directly, its public one among them.
	Endpoints []string `json:"endpoints"`
	// MappingVariesByDestIP says the device sits behind a NAT that gives
	// every destination another port ("hard NAT"): direct connections are
	// less likely.
	MappingVariesByDestIP bool `json:"mappingVariesByDestIP"`
	// Latency is the delay to each DERP region, by region name.
	Latency        map[string]DERPLatency `json:"latency"`
	ClientSupports ClientSupports         `json:"clientSupports"`
}

// DERPLatency is a device's delay to one DERP region. Preferred marks the
// region it uses as its home.
type DERPLatency struct {
	LatencyMs float64 `json:"latencyMs"`
	Preferred bool    `json:"preferred,omitempty"`
}

// ClientSupports is what a device's network allows. HairPinning is nil
// when the device could not tell.
type ClientSupports struct {
	HairPinning *bool `json:"hairPinning"`
	IPv6        bool  `json:"ipv6"`
	PCP         bool  `json:"pcp"`
	PMP         bool  `json:"pmp"`
	UDP         bool  `json:"udp"`
	UPnP        bool  `json:"upnp"`
}

// Client update states of DeviceUpdateStatus.
const (
	UpdateStatusUpdating    = "updating"
	UpdateStatusNotUpdating = "not-updating"
)

// TailnetUser is what /api/v2 reports about a user beyond API v0's User.
type TailnetUser struct {
	ID                 string     `json:"id"`
	DeviceCount        int        `json:"deviceCount"`
	LastSeen           *time.Time `json:"lastSeen"`
	CurrentlyConnected bool       `json:"currentlyConnected"`
}

// ListDevices returns every device with all its fields.
// GET /api/v2/tailnet/-/devices?fields=all
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	var out struct {
		Devices []Device `json:"devices"`
	}
	q := url.Values{"fields": {"all"}}
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/tailnet/-/devices", query: q, v2: true}, &out); err != nil {
		return nil, err
	}
	return out.Devices, nil
}

// GetDevice returns one device with all its fields.
// GET /api/v2/device/{id}?fields=all
func (c *Client) GetDevice(ctx context.Context, id string) (*Device, error) {
	var out Device
	q := url.Values{"fields": {"all"}}
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/device/" + url.PathEscape(id), query: q, v2: true}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeviceUpdateStatus says whether a client update that was started is
// still going on: "updating" from the start until the device runs a new
// version, "not-updating" otherwise. GET /api/v2/device/{id}/update-status
func (c *Client) DeviceUpdateStatus(ctx context.Context, id string) (string, error) {
	var out struct {
		Status string `json:"status"`
	}
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/device/" + url.PathEscape(id) + "/update-status", v2: true}, &out); err != nil {
		return "", err
	}
	return out.Status, nil
}

// ListTailnetUsers returns every user with when it was last seen.
// GET /api/v2/tailnet/-/users
func (c *Client) ListTailnetUsers(ctx context.Context) ([]TailnetUser, error) {
	var out struct {
		Users []TailnetUser `json:"users"`
	}
	if _, err := c.send(ctx, call{method: http.MethodGet, path: "/tailnet/-/users", v2: true}, &out); err != nil {
		return nil, err
	}
	// Tailscale's shape has no "never": a user without a device carries
	// the zero time.
	for i := range out.Users {
		if t := out.Users[i].LastSeen; t != nil && t.IsZero() {
			out.Users[i].LastSeen = nil
		}
	}
	return out.Users, nil
}
