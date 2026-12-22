package server

import (
	"net/http"
	"time"

	"github.com/panagiotis1226/head-control/internal/config"
	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// handleMeta reports server status + capabilities; the SPA polls it for the
// status banner and to decide which features to show.
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	hsStatus := s.health.get()
	// Right after startup the background monitor may not have completed its
	// first probe yet; a zero-value status would read as "headscale down".
	// Probe synchronously once instead of reporting a false outage.
	if hsStatus.CheckedAt == nil {
		s.health.probe(r.Context())
		hsStatus = s.health.get()
	}

	caps := map[string]any{
		"policyFileMounted":    s.cfg.PolicyFilePath != "",
		"extraRecords":         s.dns.Enabled(),
		"extraRecordsWritable": s.dns.Enabled() && s.dns.Writable(),
		// Headscale runs with node.device_approval: show who waits.
		"deviceApproval": hsStatus.DeviceApproval,
	}

	// Set when logins arrive through what looks like an unlisted reverse proxy.
	proxyHint := ""
	if p := s.proxyHint.Load(); p != nil && len(s.cfg.TrustedProxies) == 0 {
		proxyHint = *p
	}

	if hsStatus.APIKeyValid {
		// Remember when headscale 0.30 was first reached (see firstSeen030).
		s.firstSeen030()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"proxyHint":       proxyHint,
		"version":         Version,
		"headscale":       hsStatus,
		"headscaleUrl":    s.cfg.HeadscaleURL,
		"publicServerUrl": s.cfg.PublicServerURL,
		"basePath":        s.cfg.BasePath,
		"capabilities":    caps,
		// Tailscale clients older than this cannot connect to this headscale.
		"minClientVersion": config.MinTailscaleClient,
		"uiApiKeyId":       hsStatus.KeyID,
		"uiApiKeyPrefix":   s.hs.APIKeyPrefix(),
		// Shown next to "Log out everywhere" so the UI states the real limits.
		"session": map[string]int64{
			"idleSeconds": int64(s.cfg.SessionLifetime.Seconds()),
			"maxSeconds":  int64(s.cfg.SessionMaxLifetime.Seconds()),
		},
	})
}

// handleHeadscaleConfig returns the configuration headscale runs with, as
// headscale documents it: YAML with the keys of its configuration file,
// each with its documentation as a comment. Headscale replaces secrets with
// "<redacted>" before it answers, so none passes through here.
func (s *Server) handleHeadscaleConfig(w http.ResponseWriter, r *http.Request) {
	text, err := s.hs.Config(r.Context(), true)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"yaml": text})
}

// handleListTags returns every tag a machine has or the policy in force
// defines, with the machines that have it.
func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.hs.ListTags(r.Context(), "")
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

// handleOverview aggregates dashboard counts in one round trip.
func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	nodes, err := s.hs.ListNodes(ctx, hsclient.NodeFilter{})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	users, err := s.hs.ListUsers(ctx, hsclient.UserFilter{})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	authKeys, err := s.hs.ListAuthKeys(ctx, hsclient.AuthKeyFilter{})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	apiKeys, err := s.hs.ListAPIKeys(ctx, "")
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	now := time.Now()
	soon := now.Add(7 * 24 * time.Hour)
	keySoon := now.Add(14 * 24 * time.Hour)

	var online, expired, expiringSoon, pendingRoutes, pendingApproval int
	for _, n := range nodes {
		if n.ConnectedToControl {
			online++
		}
		if n.Expired {
			expired++
		} else if n.Expiry != nil && n.Expiry.Before(soon) {
			expiringSoon++
		}
		if !n.Approved {
			pendingApproval++
		}
		enabled := map[string]bool{}
		for _, route := range n.EnabledRoutes {
			enabled[route] = true
		}
		for _, route := range n.AdvertisedRoutes {
			if !enabled[route] {
				pendingRoutes++
			}
		}
	}
	// Approval only means something when headscale asks for it; without
	// device approval every node counts as approved or is simply let in.
	if !s.health.get().DeviceApproval {
		pendingApproval = 0
	}

	// Revoked, expired and used-up keys stay listed until headscale removes
	// them; only keys that still work count.
	var activeKeys, keysExpiringSoon int
	for _, k := range authKeys {
		if k.State != hsclient.KeyStateValid {
			continue
		}
		activeKeys++
		if k.Expiry != nil && k.Expiry.Before(keySoon) {
			keysExpiringSoon++
		}
	}
	var validAPIKeys, apiKeysExpiringSoon int
	uiKeyExpiring := false
	uiKeyID := s.health.get().KeyID
	for _, k := range apiKeys {
		if k.State != hsclient.KeyStateValid {
			continue
		}
		validAPIKeys++
		if k.Expiry != nil && k.Expiry.Before(keySoon) {
			apiKeysExpiringSoon++
			if uiKeyID != "" && k.ID == uiKeyID {
				uiKeyExpiring = true
			}
		}
	}

	recent, _ := s.st.ListAudit(store.AuditFilter{Limit: 10})

	writeJSON(w, http.StatusOK, map[string]any{
		"nodes": map[string]int{
			"total": len(nodes), "online": online, "expired": expired, "expiringSoon": expiringSoon,
			"pendingApproval": pendingApproval,
		},
		"users":                 len(users),
		"authKeys":              map[string]int{"active": activeKeys, "expiringSoon": keysExpiringSoon},
		"apiKeys":               map[string]any{"total": validAPIKeys, "expiringSoon": apiKeysExpiringSoon, "uiKeyExpiring": uiKeyExpiring},
		"pendingRouteApprovals": pendingRoutes,
		"recentAudit":           recent,
	})
}
