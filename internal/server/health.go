package server

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/panagiotis1226/head-control/internal/config"
	"github.com/panagiotis1226/head-control/internal/hsclient"
)

// HeadscaleStatus is the cached result of background health probing,
// surfaced through /api/meta and the UI status banner.
type HeadscaleStatus struct {
	Reachable   bool `json:"reachable"`
	APIKeyValid bool `json:"apiKeyValid"`
	// Healthy is headscale's own verdict; DatabaseOK is its database check.
	Healthy    bool `json:"healthy"`
	DatabaseOK bool `json:"databaseOk"`
	// Warnings are what headscale says an admin should know, such as a
	// policy file it refused. A warning never makes the server unhealthy.
	Warnings    []hsclient.HealthMessage `json:"warnings"`
	Version     string                   `json:"version,omitempty"`
	Supported   bool                     `json:"supported"`
	SupportNote string                   `json:"supportNote,omitempty"`
	// DeviceApproval says headscale runs with node.device_approval: new
	// devices wait for an admin before they join.
	DeviceApproval bool `json:"deviceApproval"`
	// KeyID and KeyExpiry describe the API key Head-Control itself uses.
	KeyID     string     `json:"keyId,omitempty"`
	KeyExpiry *time.Time `json:"keyExpiry,omitempty"`
	LatencyMs int64      `json:"latencyMs"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	LastError string     `json:"lastError,omitempty"`
}

type healthMonitor struct {
	hs  *hsclient.Client
	log *slog.Logger

	mu     sync.RWMutex
	status HeadscaleStatus
}

func newHealthMonitor(hs *hsclient.Client, log *slog.Logger) *healthMonitor {
	return &healthMonitor{hs: hs, log: log}
}

// run probes until ctx is done.
func (h *healthMonitor) run(ctx context.Context, interval time.Duration) {
	h.probe(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.probe(ctx)
		}
	}
}

func (h *healthMonitor) probe(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	prev := h.get()
	s := HeadscaleStatus{Warnings: []hsclient.HealthMessage{}}
	start := time.Now()

	version, verr := h.hs.ServerVersion(ctx)
	if verr == nil {
		s.Reachable = true
		s.Version = version
		s.Supported, s.SupportNote = evaluateSupport(version)
	}

	switch {
	case verr != nil:
		s.LastError = verr.Error()
	case tooOld(version):
		// A release before 0.30 has no API v0: every call would be a 404.
		// Say what is wrong instead of probing further.
		s.LastError = s.SupportNote
	default:
		h.probeAPI(ctx, &s, prev)
	}

	s.LatencyMs = time.Since(start).Milliseconds()
	now := time.Now().UTC()
	s.CheckedAt = &now

	h.mu.Lock()
	h.status = s
	h.mu.Unlock()

	if prev.Reachable != s.Reachable || prev.APIKeyValid != s.APIKeyValid || prev.Healthy != s.Healthy {
		h.log.Info("headscale status changed",
			"reachable", s.Reachable, "apiKeyValid", s.APIKeyValid, "healthy", s.Healthy, "version", s.Version, "err", s.LastError)
	}
}

// probeAPI asks API v0 for the server's health, the key in use and the
// settings the UI adapts to.
func (h *healthMonitor) probeAPI(ctx context.Context, s *HeadscaleStatus, prev HeadscaleStatus) {
	health, err := h.hs.Health(ctx)
	switch {
	case err == nil:
		s.APIKeyValid = true
		s.Healthy = health.Healthy
		s.DatabaseOK = health.DatabaseConnectivity
		s.Warnings = health.Warnings
	case hsclient.IsUnauthenticated(err):
		s.LastError = "headscale rejected the configured API key (expired or revoked?)"
		return
	case hsclient.IsCode(err, hsclient.CodeUnhealthy):
		// An unhealthy server may not even be able to check the key, so the
		// key is not called invalid. What was known about it is kept.
		s.APIKeyValid = prev.APIKeyValid
		s.KeyID, s.KeyExpiry, s.DeviceApproval = prev.KeyID, prev.KeyExpiry, prev.DeviceApproval
		var reasons []string
		for _, r := range hsclient.UnhealthyReasons(err) {
			reasons = append(reasons, r.Message)
		}
		s.LastError = "headscale reports it is not healthy"
		if len(reasons) > 0 {
			s.LastError += ": " + strings.Join(reasons, " ")
		}
		return
	default:
		s.LastError = err.Error()
		return
	}

	// Which key this is does not change while the process runs.
	s.KeyID, s.KeyExpiry = prev.KeyID, prev.KeyExpiry
	if s.KeyID == "" {
		if me, err := h.hs.Me(ctx); err == nil && me.Credential != nil {
			s.KeyID, s.KeyExpiry = me.Credential.ID, me.Credential.Expiry
		}
	}

	// The configuration only changes when headscale restarts, but a restart
	// is not visible from here, so it is read on every probe.
	s.DeviceApproval = prev.DeviceApproval
	if text, err := h.hs.Config(ctx, false); err == nil {
		var cfg headscaleConfig
		if yaml.Unmarshal([]byte(text), &cfg) == nil {
			s.DeviceApproval = cfg.Node.DeviceApproval
		}
	}
}

// headscaleConfig is the part of headscale's configuration Head-Control
// reads, from GET /config.
type headscaleConfig struct {
	Node struct {
		DeviceApproval bool `yaml:"device_approval"`
	} `yaml:"node"`
	DNS dnsConfigView `yaml:"dns"`
}

func (h *healthMonitor) get() HeadscaleStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.status
}

// parseMinor returns the major and minor of a headscale version.
func parseMinor(version string) (major, minor int, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(strings.SplitN(parts[1], "-", 2)[0])
	return major, minor, err1 == nil && err2 == nil
}

// tooOld reports whether version is a headscale release before the first
// one with API v0.
func tooOld(version string) bool {
	major, minor, ok := parseMinor(version)
	return ok && major == 0 && minor < config.MinHeadscaleMinor
}

// evaluateSupport compares a headscale version against the supported range.
func evaluateSupport(version string) (bool, string) {
	major, minor, ok := parseMinor(version)
	if !ok {
		return false, fmt.Sprintf("could not parse headscale version %q; this Head-Control is built for headscale 0.%d", version, config.MaxHeadscaleMinor)
	}
	switch {
	case major == 0 && minor < config.MinHeadscaleMinor:
		return false, fmt.Sprintf("headscale v%s detected. This Head-Control (0.3.x) needs headscale 0.%d or newer: it uses the API that release introduced. For headscale 0.29, use Head-Control 0.2.x (image tag hs-v0.29).",
			version, config.MinHeadscaleMinor)
	case major > 0 || minor > config.MaxHeadscaleMinor:
		return false, fmt.Sprintf("headscale v%s detected; this Head-Control was built and tested for headscale 0.%d. Headscale may change its API in any minor release, so some operations may fail — check for a newer Head-Control.",
			version, config.MaxHeadscaleMinor)
	}
	return true, ""
}
