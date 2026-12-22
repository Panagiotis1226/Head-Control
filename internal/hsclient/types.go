package hsclient

import "time"

// The types mirror the schemas of headscale's API v0 (see the pinned
// document under testdata/). IDs are strings on the wire and stay opaque
// strings end to end. Head-Control passes these objects on to its own
// frontend unchanged, so the JSON names are headscale's.

// OwnerUser is the user that owns a node or key.
type OwnerUser struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	LoginName   string `json:"loginName"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}

// Owner says who owns a node or key: one user, or tags. Exactly one side is
// set; a tagged object has User nil and at least one tag.
type Owner struct {
	User *OwnerUser `json:"user"`
	Tags []string   `json:"tags"`
}

// UserRef names a user without its details.
type UserRef struct {
	ID        string `json:"id"`
	LoginName string `json:"loginName"`
}

// NodeRef names a node without its details.
type NodeRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Node is a machine of the tailnet.
//
// Name is the name in the tailnet (what 0.29 called givenName) and Hostname
// what the machine reports about itself (0.29: name). AdvertisedRoutes is
// what the node offers, EnabledRoutes what is approved for it, ServingRoutes
// what it serves right now.
type Node struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Hostname           string            `json:"hostname"`
	FQDN               string            `json:"fqdn"`
	Owner              Owner             `json:"owner"`
	Addresses          []string          `json:"addresses"`
	ConnectedToControl bool              `json:"connectedToControl"`
	LastSeen           *time.Time        `json:"lastSeen"`
	Expiry             *time.Time        `json:"expiry"`
	Expired            bool              `json:"expired"`
	Created            time.Time         `json:"created"`
	ClientVersion      string            `json:"clientVersion"`
	UpdateAvailable    bool              `json:"updateAvailable"`
	OS                 string            `json:"os"`
	EnabledRoutes      []string          `json:"enabledRoutes"`
	AdvertisedRoutes   []string          `json:"advertisedRoutes"`
	ServingRoutes      []string          `json:"servingRoutes"`
	Ephemeral          bool              `json:"ephemeral"`
	Approved           bool              `json:"approved"`
	RegisterMethod     string            `json:"registerMethod"`
	AuthKeyID          *string           `json:"authKeyId"`
	CreatedBy          *UserRef          `json:"createdBy"`
	MachineKey         string            `json:"machineKey"`
	NodeKey            string            `json:"nodeKey"`
	DiscoKey           string            `json:"discoKey"`
	Attributes         map[string]string `json:"attributes"`
	// Revision changes with every change of the node. Sent back as
	// If-Match, it makes a write fail when the node changed meanwhile.
	Revision string `json:"revision"`
	// Problems lists the checks of headscale the node fails, such as a name
	// that is not valid.
	Problems []string `json:"problems"`
}

// Register methods of a node. Empty means headscale does not know.
const (
	RegisterMethodAuthKey = "authKey"
	RegisterMethodCLI     = "cli"
	RegisterMethodOIDC    = "oidc"
)

// User is a user of the tailnet.
type User struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	LoginName     string    `json:"loginName"`
	DisplayName   string    `json:"displayName"`
	Email         string    `json:"email"`
	ProfilePicURL string    `json:"profilePicUrl"`
	Provider      string    `json:"provider"` // "local" or "oidc"
	ProviderID    string    `json:"providerId"`
	NodeCount     int       `json:"nodeCount"`
	Nodes         []NodeRef `json:"nodes"`
	Created       time.Time `json:"created"`
}

// User providers.
const (
	ProviderLocal = "local"
	ProviderOIDC  = "oidc"
)

// AuthKey is a key a machine joins the tailnet with (0.29: pre-auth key).
// Key holds the secret and is set only in the answer that created the key.
// A deleted key is revoked, not gone: its record stays until Removal.
type AuthKey struct {
	ID          string     `json:"id"`
	Key         string     `json:"key,omitempty"`
	Prefix      string     `json:"prefix"`
	Description string     `json:"description"`
	Owner       Owner      `json:"owner"`
	CreatedBy   *UserRef   `json:"createdBy"`
	State       string     `json:"state"` // valid, used, expired, revoked
	Used        bool       `json:"used"`
	FirstUsed   *time.Time `json:"firstUsed"`
	Reusable    bool       `json:"reusable"`
	Preapproved bool       `json:"preapproved"`
	Ephemeral   bool       `json:"ephemeral"`
	Expiry      *time.Time `json:"expiry"`
	Created     *time.Time `json:"created"`
	Revoked     *time.Time `json:"revoked"`
	Removal     *time.Time `json:"removal"`
}

// States of an auth key or API key.
const (
	KeyStateValid   = "valid"
	KeyStateUsed    = "used" // auth keys only: a single-use key that was used
	KeyStateExpired = "expired"
	KeyStateRevoked = "revoked"
)

// APIKey is a key for headscale's API. Key holds the secret and is set only
// in the answer that created the key.
type APIKey struct {
	ID       string     `json:"id"`
	Key      string     `json:"key,omitempty"`
	Prefix   string     `json:"prefix"`
	Owner    *Owner     `json:"owner"`
	State    string     `json:"state"` // valid, expired, revoked
	Expiry   *time.Time `json:"expiry"`
	Created  *time.Time `json:"created"`
	LastSeen *time.Time `json:"lastSeen"`
	Revoked  *time.Time `json:"revoked"`
	Removal  *time.Time `json:"removal"`
}

// Policy is the policy in force and where headscale keeps it.
type Policy struct {
	Policy string `json:"policy"`
	// Updated is nil when nothing is stored (and after a dry run).
	Updated *time.Time `json:"updated"`
	// Mode is "database" or "file"; Path is the file in file mode.
	Mode string `json:"mode"`
	Path string `json:"path"`
	// ETag comes from the response header, not the body. Sent back as
	// If-Match on SetPolicy, it makes the write fail when the policy changed
	// meanwhile. Empty after a dry run.
	ETag string `json:"etag,omitempty"`
}

// Policy modes.
const (
	PolicyModeDatabase = "database"
	PolicyModeFile     = "file"
)

// HealthMessage is a warning of a healthy server or a reason of an unhealthy
// one. New codes may appear in any release.
type HealthMessage struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// Health is the answer of a healthy server. An unhealthy one answers 503
// with the problem "unhealthy"; see UnhealthyReasons.
type Health struct {
	Healthy              bool            `json:"healthy"`
	DatabaseConnectivity bool            `json:"databaseConnectivity"`
	Warnings             []HealthMessage `json:"warnings"`
}

// VersionInfo is what headscale says about its own build.
type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"buildTime"`
	Dirty     bool   `json:"dirty"`
	Go        struct {
		Version string `json:"version"`
		OS      string `json:"os"`
		Arch    string `json:"arch"`
	} `json:"go"`
}

// Credential is the credential a request was made with.
type Credential struct {
	Kind   string     `json:"kind"`
	ID     string     `json:"id"`
	Prefix string     `json:"prefix"`
	Expiry *time.Time `json:"expiry"`
	Owner  *Owner     `json:"owner"`
}

// Me is who headscale takes the caller for.
type Me struct {
	Principal struct {
		Kind string   `json:"kind"`
		User *UserRef `json:"user"`
	} `json:"principal"`
	// Credential is nil for a caller without one (the unix socket).
	Credential    *Credential `json:"credential"`
	Authorization struct {
		Scopes    []string `json:"scopes"`
		Tags      []string `json:"tags"`
		Resources string   `json:"resources"`
	} `json:"authorization"`
}

// AuthRequest is something a machine waits for an answer to: a registration
// (answer with RegisterAuthRequest or RejectAuthRequest) or an SSH check
// (ApproveAuthRequest or RejectAuthRequest).
type AuthRequest struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Hostname string `json:"hostname"`
	// Source and Destination are set for an SSH check.
	Source      *NodeRef `json:"source"`
	Destination *NodeRef `json:"destination"`
}

// Kinds of auth request.
const (
	AuthRequestRegistration = "registration"
	AuthRequestSSHCheck     = "sshCheck"
)

// Tag is a tag with the nodes that have it. InPolicy says whether the
// policy in force defines it.
type Tag struct {
	Tag       string    `json:"tag"`
	InPolicy  bool      `json:"inPolicy"`
	NodeCount int       `json:"nodeCount"`
	Nodes     []NodeRef `json:"nodes"`
}

// DeletedUser is what deleting a user removed, or with a dry run what it
// would remove. Expect identifies that state: sent with the real delete, it
// refuses the delete when a node or key of the user came or went since.
type DeletedUser struct {
	Nodes        []NodeRef `json:"nodes"`
	AuthKeyCount int       `json:"authKeyCount"`
	APIKeyCount  int       `json:"apiKeyCount"`
	Expect       string    `json:"expect"`
}

// CreateUserRequest is the body of CreateUser.
type CreateUserRequest struct {
	Name          string `json:"name"`
	DisplayName   string `json:"displayName,omitempty"`
	Email         string `json:"email,omitempty"`
	ProfilePicURL string `json:"profilePicUrl,omitempty"`
}

// UserUpdate changes the fields that are set and leaves the others.
type UserUpdate struct {
	Name          *string `json:"name,omitempty"`
	DisplayName   *string `json:"displayName,omitempty"`
	Email         *string `json:"email,omitempty"`
	ProfilePicURL *string `json:"profilePicUrl,omitempty"`
}

// CreateAuthKeyRequest is the body of CreateAuthKey. A key is for one user
// (UserID) or for tags, never both. Expiry is required by headscale.
type CreateAuthKeyRequest struct {
	UserID      string    `json:"userId,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	Description string    `json:"description,omitempty"`
	Reusable    bool      `json:"reusable,omitempty"`
	Ephemeral   bool      `json:"ephemeral,omitempty"`
	Preapproved bool      `json:"preapproved,omitempty"`
	Expiry      time.Time `json:"expiry"`
}

// DebugNodeRequest is the body of CreateDebugNode.
type DebugNodeRequest struct {
	AuthID   string   `json:"authId"`
	Hostname string   `json:"hostname"`
	Routes   []string `json:"routes"`
}
