// SPDX-License-Identifier: MIT

// Package server is Hangar's HTTP server: the client API (/v1), the publisher API
// (/api/v1), sign-in (/auth), operations endpoints and the embedded web UI.
package server

import (
	"context"
	"errors"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/trace"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/Imposter/hangar/internal/auth"
	"github.com/Imposter/hangar/internal/claimpath"
	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/manifest"
	"github.com/Imposter/hangar/internal/metrics"
	"github.com/Imposter/hangar/internal/ratelimit"
	"github.com/Imposter/hangar/internal/storage"
	"github.com/Imposter/hangar/internal/telemetry"
)

// Options are what a server is built from.
type Options struct {
	Config *config.Config
	DB     *db.DB
	Store  storage.Store
	Signer *manifest.Signer // nil: manifests are not signed
	Logger *slog.Logger
	// Metrics and Prometheus (serving /metrics) come from internal/telemetry. Both nil: a
	// Prometheus-only meter provider of the server's own.
	Metrics    *metrics.Metrics
	Prometheus http.Handler
	// Tracer makes spans (nil: no tracing).
	Tracer  trace.TracerProvider
	UI      fs.FS // nil: no web UI
	Version string
	// HTTPClient talks to the OIDC provider (nil: http.DefaultClient with a timeout).
	HTTPClient *http.Client
}

// Server handles every route.
type Server struct {
	cfg     *config.Config
	db      *db.DB
	store   storage.Store
	signer  *manifest.Signer
	log     *slog.Logger
	metrics *metrics.Metrics
	prom    http.Handler
	tracer  trace.TracerProvider
	ui      fs.FS
	version string

	authz    *auth.Authorizer
	rp       *auth.RP     // nil without OIDC
	bearer   *auth.Bearer // nil without OIDC
	provider *auth.Provider

	clientLimit  *ratelimit.Limiter // per IP, /v1
	installLimit *ratelimit.Limiter // per install
	authFail     *ratelimit.Limiter // failed authentications per IP

	parts partLocks // one request per chunked upload at a time

	mux *http.ServeMux
}

// New builds a server.
func New(o Options) (*Server, error) {
	c := o.Config
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Metrics == nil && o.Prometheus == nil {
		reader, h, err := telemetry.PrometheusReader()
		if err != nil {
			return nil, err
		}
		if o.Metrics, err = metrics.New(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), o.Version); err != nil {
			return nil, err
		}
		o.Prometheus = h
	}
	if o.Prometheus == nil {
		o.Prometheus = http.NotFoundHandler()
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	o.HTTPClient = telemetry.Client(o.HTTPClient, o.Tracer, "oidc")
	o.Store = telemetry.Store(o.Store, o.Tracer, c.Storage.Driver)
	s := &Server{
		cfg: c, db: o.DB, store: o.Store, signer: o.Signer, log: o.Logger, metrics: o.Metrics, prom: o.Prometheus, tracer: o.Tracer, ui: o.UI, version: o.Version,
		authz:        &auth.Authorizer{Roles: auth.RoleNames{Viewer: c.Auth.Roles.Viewer, Publisher: c.Auth.Roles.Publisher, Admin: c.Auth.Roles.Admin}, AllowAnyUser: c.Auth.AllowAnyUser, ServiceClients: serviceClients(c.Auth.ServiceClients)},
		clientLimit:  ratelimit.New(*c.Limits.ClientRPSPerIP, c.Limits.ClientBurst),
		installLimit: ratelimit.New(c.Limits.InstallRPS, c.Limits.InstallBurst),
		authFail:     ratelimit.New(float64(c.Limits.AuthFailuresPerMinute)/60, c.Limits.AuthFailuresPerMinute),
	}
	rolesPath, err := claimpath.Parse(c.Auth.RolesClaim)
	if err != nil {
		return nil, err
	}
	if c.Auth.OIDCEnabled() {
		s.provider = &auth.Provider{Issuer: c.Auth.Issuer, Client: o.HTTPClient, RetryInterval: 5 * time.Second}
		s.rp = &auth.RP{Provider: s.provider, ClientID: c.Auth.ClientID, ClientSecret: c.Auth.ClientSecret, RedirectURL: c.Auth.RedirectURL, Scopes: c.Auth.Scopes, RolesPath: rolesPath}
		s.bearer = &auth.Bearer{
			Validator: &auth.Validator{
				Issuer: c.Auth.Issuer, Audience: c.Auth.Audience, TokenTypes: c.Auth.TokenTypes, Algorithms: c.Auth.Algorithms, Leeway: 30 * time.Second,
				Keys: &auth.JWKS{URL: s.provider.JWKSURL, Client: o.HTTPClient, MinInterval: c.Auth.JWKSRefreshInterval.D(), MaxAge: 24 * time.Hour},
			},
			RolesPath: rolesPath,
		}
		if in := c.Auth.Introspection; in.Enabled {
			ep := s.provider.IntrospectionURL
			if in.Endpoint != "" {
				ep = func(context.Context) (string, error) { return in.Endpoint, nil }
			}
			id, secret := in.ClientID, in.ClientSecret
			if id == "" {
				id, secret = c.Auth.ClientID, c.Auth.ClientSecret
			}
			s.bearer.Introspector = &auth.Introspector{Endpoint: ep, ClientID: id, ClientSecret: secret, Issuer: c.Auth.Issuer, Audience: c.Auth.Audience, Client: o.HTTPClient}
		}
	}
	s.routes()
	return s, nil
}

// Handler is the whole server, with its middleware.
func (s *Server) Handler() http.Handler {
	return s.middleware(s.mux)
}

// MetricsHandler serves /metrics, for a separate metrics_listen.
func (s *Server) MetricsHandler() http.Handler { return s.prom }

func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m

	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("GET /readyz", s.handleReady)
	if s.cfg.MetricsListen == "" {
		m.Handle("GET /metrics", s.prom)
	}

	// Client API: routed by hand, since its paths mix fixed and product segments in ways
	// ServeMux patterns can't tell apart.
	m.HandleFunc("/v1/", s.handleClient)

	// Sign-in.
	m.HandleFunc("GET /auth/login", s.handleLogin)
	m.HandleFunc("GET /auth/callback", s.handleCallback)
	m.HandleFunc("POST /auth/logout", s.handleLogout)

	// Publisher API.
	a := func(pattern string, need auth.Level, h apiHandler) { m.Handle(pattern, s.api(need, h)) }
	m.HandleFunc("GET /api/v1/info", s.handleInfo)
	a("GET /api/v1/me", auth.None, s.handleMe)
	a("GET /api/v1/products", auth.Read, s.listProducts)
	a("POST /api/v1/products", auth.Admin, s.createProduct)
	a("GET /api/v1/products/{p}", auth.Read, s.getProduct)
	a("PATCH /api/v1/products/{p}", auth.Admin, s.updateProduct)
	a("DELETE /api/v1/products/{p}", auth.Admin, s.deleteProduct)
	a("POST /api/v1/products/{p}/install-key", auth.Admin, s.rotateInstallKey)
	a("DELETE /api/v1/products/{p}/install-key", auth.Admin, s.removeInstallKey)

	a("GET /api/v1/products/{p}/platforms", auth.Read, s.listPlatforms)
	a("POST /api/v1/products/{p}/platforms", auth.Admin, s.createPlatform)
	a("DELETE /api/v1/products/{p}/platforms/{pl}", auth.Admin, s.deletePlatform)

	a("GET /api/v1/products/{p}/channels", auth.Read, s.listChannels)
	a("POST /api/v1/products/{p}/channels", auth.Admin, s.createChannel)
	a("DELETE /api/v1/products/{p}/channels/{c}", auth.Admin, s.deleteChannel)
	a("PUT /api/v1/products/{p}/channels/{c}/release", auth.Publish, s.setChannelRelease)
	a("PATCH /api/v1/products/{p}/channels/{c}/rollout", auth.Publish, s.setRollout)
	a("GET /api/v1/products/{p}/channels/{c}/history", auth.Read, s.channelHistory)

	a("GET /api/v1/products/{p}/releases", auth.Read, s.listReleases)
	a("POST /api/v1/products/{p}/releases", auth.Publish, s.createRelease)
	a("GET /api/v1/products/{p}/releases/{v}", auth.Read, s.getRelease)
	a("PATCH /api/v1/products/{p}/releases/{v}", auth.Publish, s.updateRelease)
	a("DELETE /api/v1/products/{p}/releases/{v}", auth.Publish, s.deleteRelease)
	a("POST /api/v1/products/{p}/releases/{v}/publish", auth.Publish, s.publishRelease)
	a("POST /api/v1/products/{p}/releases/{v}/yank", auth.Publish, s.yankRelease)
	a("PUT /api/v1/products/{p}/releases/{v}/artifacts/{name}", auth.Publish, s.putArtifact)
	a("POST /api/v1/products/{p}/releases/{v}/artifacts/{name}/form", auth.Publish, s.putArtifactForm)
	a("GET /api/v1/products/{p}/releases/{v}/artifacts/{name}", auth.Read, s.downloadArtifact)
	a("DELETE /api/v1/products/{p}/releases/{v}/artifacts/{name}", auth.Publish, s.deleteArtifact)
	a("POST /api/v1/products/{p}/releases/{v}/uploads", auth.Publish, s.createUpload)
	a("GET /api/v1/products/{p}/releases/{v}/uploads/{id}", auth.Publish, s.getUpload)
	a("PUT /api/v1/products/{p}/releases/{v}/uploads/{id}/parts/{n}", auth.Publish, s.putPart)
	a("POST /api/v1/products/{p}/releases/{v}/uploads/{id}/complete", auth.Publish, s.completeUpload)
	a("DELETE /api/v1/products/{p}/releases/{v}/uploads/{id}", auth.Publish, s.deleteUpload)

	a("GET /api/v1/products/{p}/installs", auth.Read, s.listInstalls)
	a("POST /api/v1/products/{p}/installs/bulk", auth.Publish, s.bulkInstalls)
	a("GET /api/v1/products/{p}/installs/{id}", auth.Read, s.getInstall)
	a("PATCH /api/v1/products/{p}/installs/{id}", auth.Publish, s.patchInstall)
	a("DELETE /api/v1/products/{p}/installs/{id}", auth.Admin, s.deleteInstall)

	a("GET /api/v1/audit", auth.Admin, s.listAudit)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})

	// The web UI: everything else.
	m.HandleFunc("/", s.handleUI)
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{"database": "ok", "storage": "ok"}
	ok := true
	if err := s.db.Ping(ctx); err != nil {
		checks["database"], ok = err.Error(), false
	}
	var err error
	if p, isP := s.store.(storage.Pinger); isP {
		err = p.Ping(ctx)
	} else if _, err = s.store.Stat(ctx, "readyz"); errors.Is(err, storage.ErrNotFound) {
		err = nil
	}
	if err != nil {
		checks["storage"], ok = err.Error(), false
	}
	code := http.StatusOK
	if !ok {
		code = http.StatusServiceUnavailable
		s.log.Warn("not ready", "checks", checks)
	}
	writeJSON(w, code, checks)
}

// Sweep deletes expired sessions and login states every interval until ctx ends.
func (s *Server) Sweep(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.db.Sweep(ctx); err != nil {
				s.log.Warn("sweep", "err", err)
			}
			if err := s.SweepUploads(ctx); err != nil {
				s.log.Warn("sweeping uploads", "err", err)
			}
		}
	}
}

func serviceClients(m map[string]string) map[string]auth.Level {
	out := map[string]auth.Level{}
	for id, l := range m {
		switch l {
		case "viewer":
			out[id] = auth.Read
		case "publisher":
			out[id] = auth.Publish
		case "admin":
			out[id] = auth.Admin
		}
	}
	return out
}
