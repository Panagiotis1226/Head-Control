package hsclient

// CoveredOperations lists every operation of headscale's API v0 this client
// calls, as "METHOD /path" with the path templates of the pinned document.
// The contract test drives each client method against a recording server and
// asserts that what was sent is exactly this list, and that each entry, its
// query parameters and its body members exist in the document.
func CoveredOperations() []string {
	return []string{
		// Nodes
		"GET /api/headscale/v0/nodes",                     // ListNodes
		"GET /api/headscale/v0/nodes/{id}",                // GetNode
		"DELETE /api/headscale/v0/nodes/{id}",             // DeleteNode
		"PATCH /api/headscale/v0/nodes/{id}",              // UpdateNode
		"POST /api/headscale/v0/nodes/{id}/expire",        // ExpireNode
		"PUT /api/headscale/v0/nodes/{id}/tags",           // SetNodeTags
		"PUT /api/headscale/v0/nodes/{id}/routes",         // SetNodeRoutes
		"PUT /api/headscale/v0/nodes/{id}/approval",       // SetNodeApproval
		"POST /api/headscale/v0/nodes/{id}/update-client", // UpdateNodeClient
		"POST /api/headscale/v0/debug/nodes",              // CreateDebugNode
		// Users
		"GET /api/headscale/v0/users",         // ListUsers
		"POST /api/headscale/v0/users",        // CreateUser
		"GET /api/headscale/v0/users/{id}",    // GetUser
		"PATCH /api/headscale/v0/users/{id}",  // UpdateUser
		"DELETE /api/headscale/v0/users/{id}", // DeleteUser
		// Auth keys
		"GET /api/headscale/v0/auth-keys",         // ListAuthKeys
		"POST /api/headscale/v0/auth-keys",        // CreateAuthKey
		"GET /api/headscale/v0/auth-keys/{id}",    // GetAuthKey
		"DELETE /api/headscale/v0/auth-keys/{id}", // RevokeAuthKey
		// API keys
		"GET /api/headscale/v0/api-keys",         // ListAPIKeys
		"POST /api/headscale/v0/api-keys",        // CreateAPIKey
		"GET /api/headscale/v0/api-keys/{id}",    // GetAPIKey
		"DELETE /api/headscale/v0/api-keys/{id}", // RevokeAPIKey
		// OAuth clients
		"GET /api/headscale/v0/oauth-clients",         // ListOAuthClients
		"POST /api/headscale/v0/oauth-clients",        // CreateOAuthClient
		"GET /api/headscale/v0/oauth-clients/{id}",    // GetOAuthClient
		"DELETE /api/headscale/v0/oauth-clients/{id}", // RevokeOAuthClient
		// Auth requests
		"GET /api/headscale/v0/auth-requests/{id}",           // GetAuthRequest
		"POST /api/headscale/v0/auth-requests/{id}/register", // RegisterAuthRequest
		"POST /api/headscale/v0/auth-requests/{id}/approve",  // ApproveAuthRequest
		"POST /api/headscale/v0/auth-requests/{id}/reject",   // RejectAuthRequest
		// Policy
		"GET /api/headscale/v0/policy",         // GetPolicy
		"PUT /api/headscale/v0/policy",         // SetPolicy, CheckPolicy
		"POST /api/headscale/v0/policy/reload", // ReloadPolicy
		// Server
		"GET /api/headscale/v0/health",  // Health
		"GET /api/headscale/v0/me",      // Me
		"GET /api/headscale/v0/version", // Version
		"GET /api/headscale/v0/config",  // Config
		"GET /api/headscale/v0/tags",    // ListTags
	}
}

// UnusedOperations lists the operations of API v0 this client deliberately
// does not call yet, with the reason. Together with CoveredOperations it
// must account for every operation of the pinned document, so an operation
// headscale adds or removes fails the contract test until someone decides.
func UnusedOperations() map[string]string {
	return map[string]string{}
}

// TailscaleOperations lists the calls that go to /api/v2, the part of
// Tailscale's API headscale serves: what API v0 does not report. Everything
// v0 can do goes to v0.
func TailscaleOperations() []string {
	return []string{
		"GET /api/v2/tailnet/-/devices",         // ListDevices
		"GET /api/v2/device/{id}",               // GetDevice
		"GET /api/v2/device/{id}/update-status", // DeviceUpdateStatus
		"GET /api/v2/tailnet/-/users",           // ListTailnetUsers
	}
}

// LegacyOperations lists the calls that still go to the frozen /api/v1,
// because API v0 has no form of them. Headscale removes /api/v1 in 0.33.
func LegacyOperations() []string {
	return []string{
		"POST /api/v1/node/backfillips", // BackfillNodeIPs
	}
}
