// Package server wires Head-Control's HTTP surface: the session-guarded JSON
// API under /api and the embedded SPA everywhere else. Everything is
// same-origin — the headscale API key never leaves this process.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/panagiotis1226/head-control/internal/auth"
	"github.com/panagiotis1226/head-control/internal/config"
	"github.com/panagiotis1226/head-control/internal/dnsrecords"
	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/policy"
	"github.com/panagiotis1226/head-control/internal/store"
	"github.com/panagiotis1226/head-control/internal/webui"
)

// Version is stamped at build time via -ldflags.
var Version = "dev"

// Server holds all wiring.
type Server struct {
	cfg    *config.Config
	log    *slog.Logger
	hs     *hsclient.Client
	st     *store.Store
	auth   *auth.Manager
	policy *policy.Manager
	dns    *dnsrecords.Manager
	health *healthMonitor

	warnProxy sync.Once // one-time hint about an unlisted reverse proxy
	// proxyHint is the address a login arrived from carrying X-Forwarded-For
	// while TRUSTED_PROXIES was unset: probably an unlisted reverse proxy.
	// Shown in Settings so the upgrade step is hard to miss.
	proxyHint atomic.Pointer[string]

	blockedMu    sync.Mutex
	blockedAudit map[string]time.Time // last "source blocked" audit entry per source
}

// New assembles a Server from configuration.
func New(cfg *config.Config, log *slog.Logger, hs *hsclient.Client, st *store.Store) *Server {
	s := &Server{
		cfg:    cfg,
		log:    log,
		hs:     hs,
		st:     st,
		auth:   auth.New(st, cfg.AdminPassword, cfg.AdminPasswordHash, cfg.SessionLifetime, cfg.SessionMaxLifetime, cfg.CookieSecure),
		policy: policy.New(hs, st, log, cfg.PolicyFilePath),
		dns:    dnsrecords.New(cfg.ExtraRecordsPath, st),
		health: newHealthMonitor(hs, log),

		blockedAudit: map[string]time.Time{},
	}
	if ended, err := s.auth.SyncCredential(); err != nil {
		log.Warn("could not check whether the admin password changed", "err", err)
	} else if ended {
		log.Info("the admin password changed since the last start; all sessions were ended")
	}
	return s
}

// Run starts background workers and serves HTTP until ctx is canceled.
func (s *Server) Run(ctx context.Context) error {
	go s.health.run(ctx, s.cfg.HealthInterval)
	go s.housekeeping(ctx)

	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Bodies are small JSON (1 MiB cap). The write timeout covers the
		// slowest handler: a policy save makes up to three headscale calls,
		// each bounded by the 30s client timeout.
		ReadTimeout:    30 * time.Second,
		WriteTimeout:   2 * time.Minute,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	s.log.Info("head-control listening", "addr", s.cfg.ListenAddr, "basePath", s.cfg.BasePath, "version", Version)

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

// Retention of Head-Control's own history. Nothing here is tailnet state.
const (
	auditRetention       = 90 * 24 * time.Hour
	handoffRetention     = 90 * 24 * time.Hour
	keepPolicyVersions   = 200 // every save and every externally observed change adds one
	keepDNSRecordHistory = 100
)

// housekeeping prunes expired sessions and old history at start and then
// hourly, so the database does not grow without bound.
func (s *Server) housekeeping(ctx context.Context) {
	s.prune()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.prune()
		}
	}
}

func (s *Server) prune() {
	warn := func(what string, err error) {
		if err != nil {
			s.log.Warn("housekeeping failed", "task", what, "err", err)
		}
	}
	warn("sessions", s.st.PruneSessions())
	warn("audit log", s.st.PruneAudit(auditRetention))
	_, err := s.st.PrunePolicyVersions(keepPolicyVersions)
	warn("policy history", err)
	_, err = s.st.PruneExtraRecordsVersions(keepDNSRecordHistory)
	warn("dns record history", err)
	_, err = s.st.PruneHandoffs(handoffRetention)
	warn("registration history", err)
}

// Handler builds the full HTTP handler (API + SPA), honoring BASE_PATH.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	r.Use(securityHeaders(s.cfg.CookieSecure))

	r.Route("/api", s.apiRoutes)
	r.NotFound(webui.SPAHandler(s.cfg.BasePath, s.log))

	if s.cfg.BasePath == "" {
		return r
	}
	// Serve everything under BASE_PATH; redirect the bare root there.
	outer := chi.NewRouter()
	outer.Mount(s.cfg.BasePath, http.StripPrefix(s.cfg.BasePath, r))
	outer.Get("/", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, s.cfg.BasePath+"/", http.StatusTemporaryRedirect)
	})
	return outer
}

func (s *Server) apiRoutes(r chi.Router) {
	r.Use(noStore)

	// Unauthenticated: login + session introspection.
	r.Post("/auth/login", s.handleLogin)
	r.Get("/auth/session", s.handleSession)

	// Everything else requires a session; mutations also need CSRF.
	r.Group(func(r chi.Router) {
		r.Use(s.requireAuth)
		r.Use(s.requireCSRF)

		r.Post("/auth/logout", s.handleLogout)
		r.Post("/auth/logout-all", s.handleLogoutAll)

		r.Get("/meta", s.handleMeta)
		r.Get("/overview", s.handleOverview)

		r.Get("/hs/users", s.handleListUsers)
		r.Post("/hs/users", s.handleCreateUser)
		r.Patch("/hs/users/{id}", s.handleUpdateUser)
		r.Delete("/hs/users/{id}", s.handleDeleteUser)

		r.Get("/hs/nodes", s.handleListNodes)
		r.Get("/hs/nodes/{id}", s.handleGetNode)
		r.Delete("/hs/nodes/{id}", s.handleDeleteNode)
		r.Post("/hs/nodes/{id}/rename", s.handleRenameNode)
		r.Post("/hs/nodes/{id}/tags", s.handleSetTags)
		r.Post("/hs/nodes/{id}/expire", s.handleExpireNode)
		r.Post("/hs/nodes/{id}/routes", s.handleSetRoutes)
		r.Post("/hs/nodes/{id}/approval", s.handleSetApproval)
		r.Post("/hs/nodes/{id}/update-client", s.handleUpdateClient)
		r.Get("/hs/nodes/{id}/details", s.handleNodeDetails)
		r.Get("/hs/devices", s.handleListDevices)
		r.Get("/hs/users/activity", s.handleUserActivity)
		r.Post("/hs/nodes/backfillips", s.handleBackfillIPs)
		r.Post("/hs/debug/node", s.handleDebugCreateNode)

		r.Post("/hs/auth/lookup", s.handleAuthLookup)
		r.Post("/hs/register", s.handleRegister)
		r.Post("/hs/auth/approve", s.handleAuthApprove)
		r.Post("/hs/auth/reject", s.handleAuthReject)
		r.Get("/handoffs", s.handleListHandoffs)

		r.Get("/hs/tags", s.handleListTags)
		r.Get("/hs/config", s.handleHeadscaleConfig)

		r.Get("/hs/authkeys", s.handleListAuthKeys)
		r.Post("/hs/authkeys", s.handleCreateAuthKey)
		r.Delete("/hs/authkeys/{id}", s.handleRevokeAuthKey)
		r.Put("/keylabels/{id}", s.handleSetKeyLabel)

		r.Get("/hs/apikeys", s.handleListAPIKeys)
		r.Post("/hs/apikeys", s.handleCreateAPIKey)
		r.Delete("/hs/apikeys/{id}", s.handleRevokeAPIKey)

		r.Get("/hs/oauthclients", s.handleListOAuthClients)
		r.Post("/hs/oauthclients", s.handleCreateOAuthClient)
		r.Delete("/hs/oauthclients/{id}", s.handleRevokeOAuthClient)

		r.Get("/policy", s.handleGetPolicy)
		r.Put("/policy", s.handleSetPolicy)
		r.Post("/policy/check", s.handleCheckPolicy)
		r.Post("/policy/reload", s.handleReloadPolicy)
		r.Get("/policy/versions", s.handleListPolicyVersions)
		r.Get("/policy/versions/{id}", s.handleGetPolicyVersion)
		r.Get("/policy/model", s.handleGetPolicyModel)
		r.Put("/policy/model", s.handleSavePolicyModel)

		r.Get("/dns", s.handleGetDNS)
		r.Put("/dns/records", s.handleSaveDNSRecords)

		r.Get("/audit", s.handleListAudit)
		r.Post("/audit/purge", s.handlePurgeAudit)

		r.Get("/backup/database", s.handleBackupDatabase)
		r.Post("/backup/restore", s.handleBackupRestore)
		r.Get("/backup/export", s.handleBackupExport)
	})
}

// audit records a UI action; failures to write audit rows are logged, never
// surfaced (the action itself already succeeded or failed on its own).
func (s *Server) audit(e store.AuditEntry) {
	if err := s.st.AppendAudit(e); err != nil {
		s.log.Warn("audit write failed", "err", err)
	}
}
