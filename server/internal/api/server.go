package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/clientip"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/harbor"
	"github.com/alvarorg14/openlicensd/server/internal/logging"
	appmetrics "github.com/alvarorg14/openlicensd/server/internal/metrics"
	appoidc "github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/ratelimit"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/alvarorg14/openlicensd/server/internal/version"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type Server struct {
	cfg           *config.Config
	auth          *auth.Service
	store         *store.Store
	harbor        *harbor.Client
	oidcProviders map[string]*oidcProvider
	oidcOrder     []string
	limiter       ratelimit.Limiter
	clientIP      *clientip.Resolver
	logger        *slog.Logger
	metrics       *appmetrics.Metrics
}

func New(ctx context.Context, cfg *config.Config, st *store.Store, logger *slog.Logger) (*Server, error) {
	sessionTTL := time.Duration(cfg.SessionTTLHours) * time.Hour
	clientIP, err := clientip.NewResolver(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}

	var metrics *appmetrics.Metrics
	if cfg.Metrics.Enabled {
		var poolStat func() *appmetrics.PoolStat
		if st != nil {
			poolStat = st.PoolStat
		}
		metrics = appmetrics.New(version.Version, poolStat)
	}

	srv := &Server{
		cfg:   cfg,
		auth:  auth.NewService(st, sessionTTL, cfg.CookieSecure, logger, time.Duration(cfg.SessionMaxLifetimeHours)*time.Hour),
		store: st,
		limiter: ratelimit.New(cfg.RateLimit, ratelimit.Deps{
			Buckets: st,
			Logger:  logger,
			Metrics: metrics,
		}),
		clientIP: clientIP,
		logger:   logger,
		metrics:  metrics,
	}

	if cfg.Harbor.Enabled {
		client, err := harbor.New(
			cfg.Harbor.URL,
			cfg.Harbor.AdminUsername,
			cfg.Harbor.AdminPassword,
			cfg.Harbor.InsecureSkipVerify,
			cfg.Harbor.Debug,
			logger,
		)
		if err != nil {
			return nil, err
		}
		srv.harbor = client
	}

	srv.oidcProviders = make(map[string]*oidcProvider)
	for _, providerCfg := range cfg.OIDC.EffectiveProviders() {
		client, err := appoidc.New(ctx, appoidc.Config{IssuerURL: providerCfg.IssuerURL, ClientID: providerCfg.ClientID, ClientSecret: providerCfg.ClientSecret, RedirectURL: providerCfg.RedirectURL, Scopes: providerCfg.Scopes})
		if err != nil {
			return nil, fmt.Errorf("initialize OIDC provider %q: %w", providerCfg.ID, err)
		}
		srv.oidcProviders[providerCfg.ID] = &oidcProvider{config: providerCfg, client: client}
		srv.oidcOrder = append(srv.oidcOrder, providerCfg.ID)
	}
	if cfg.OIDC.RevokeSessionsOnProviderDisable {
		issuers := make([]string, 0, len(srv.oidcOrder))
		for _, id := range srv.oidcOrder {
			issuers = append(issuers, srv.oidcProviders[id].config.IssuerURL)
		}
		if st == nil {
			return nil, fmt.Errorf("provider session policy requires a database")
		}
		count, err := st.RevokeSessionsForDisabledOIDCIssuers(ctx, issuers)
		if err != nil {
			return nil, fmt.Errorf("revoke disabled provider sessions: %w", err)
		}
		srv.auth.SetEnabledOIDCIssuers(issuers)
		logger.Info("disabled provider session policy applied", slog.Int64("revoked_sessions", count))
	}

	return srv, nil
}

func (s *Server) Router(staticHandler http.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.ClientIPFromRemoteAddr)
	r.Use(logging.RequestLogger(s.logger))
	r.Use(requestTimeout(s.cfg.RequestTimeout()))
	r.Use(requestBodyLimit(int64(s.cfg.RequestBodyMaxBytes)))
	if s.metrics != nil {
		r.Use(appmetrics.Middleware(s.metrics))
	}
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders(s.cfg.CookieSecure))

	r.Get("/healthz", s.handleHealthz)
	r.Get("/readyz", s.handleReadyz)

	r.Route("/api/v1", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(s.rateLimit(ratelimit.ScopeLogin))
			r.Post("/auth/login", s.handleLogin)
			if s.cfg.OIDC.Enabled {
				r.Get("/auth/oidc/login", s.handleOIDCLogin)
				r.Get("/auth/oidc/callback", s.handleOIDCCallback)
				r.Get("/auth/oidc/{provider}/login", s.handleOIDCLogin)
				r.Get("/auth/oidc/{provider}/callback", s.handleOIDCCallback)
			}
		})
		r.Get("/auth/providers", s.handleAuthProviders)
		r.Group(func(r chi.Router) {
			r.Use(s.rateLimit(ratelimit.ScopePublic))
			r.Post("/validate", s.handleValidate)
			if s.cfg.Harbor.Enabled {
				r.Post("/registry-credentials", s.handleRegistryCredentials)
			}
		})

		r.Group(func(r chi.Router) {
			r.Use(s.auth.Middleware)
			r.Use(s.rateLimitPrincipal(ratelimit.ScopeAuthenticated))
			r.Use(s.auditMutations)

			r.Get("/auth/me", s.handleMe)
			r.Post("/auth/logout", s.handleLogout)
			r.Post("/auth/password", s.handleChangeOwnPassword)
			r.Post("/auth/reauthenticate", s.handleLocalReauthentication)
			r.Get("/auth/reauthenticate", s.handleReauthenticationStatus)
			r.Post("/auth/reauthenticate/{provider}", s.handleStartOIDCReauthentication)
			r.Get("/auth/identities", s.handleOwnIdentities)
			r.Post("/auth/identities/{provider}/link", s.handleStartIdentityLink)
			r.Post("/auth/identities/confirm", s.handleConfirmIdentityLink)
			r.Post("/auth/identities/preview", s.handlePreviewIdentityLink)
			r.Post("/auth/identities/cancel", s.handleCancelIdentityLink)
			r.Delete("/auth/identities/{identity_id}", s.handleUnlinkIdentity)

			r.Group(func(r chi.Router) {
				r.Use(auth.RequireRole(store.RoleViewer, store.RoleOperator, store.RoleAdmin))

				r.Get("/licenses/stats", s.handleLicenseStats)
				r.Get("/licenses", s.handleListLicenses)
				r.Get("/licenses/{id}", s.handleGetLicense)
				r.Get("/licenses/{id}/machines", s.handleListLicenseMachines)
				r.Get("/products", s.handleListProducts)
				r.Get("/products/{id}", s.handleGetProduct)
				r.Get("/policies", s.handleListPolicies)
				r.Get("/policies/{id}", s.handleGetPolicy)
			})

			r.Group(func(r chi.Router) {
				r.Use(auth.RequireRole(store.RoleOperator, store.RoleAdmin))

				r.Post("/licenses", s.handleCreateLicense)
				r.Patch("/licenses/{id}", s.handleUpdateLicense)
				r.Delete("/licenses/{id}", s.handleDeleteLicense)
				r.Patch("/licenses/{id}/revoke", s.handleRevokeLicense)
				r.Patch("/licenses/{id}/unrevoke", s.handleUnrevokeLicense)
				r.Patch("/licenses/{id}/machines/{machine_id}", s.handleUpdateLicenseMachine)
				r.Delete("/licenses/{id}/machines/{machine_id}", s.handleReleaseLicenseMachine)

				r.Post("/products", s.handleCreateProduct)
				r.Patch("/products/{id}", s.handleUpdateProduct)
				r.Delete("/products/{id}", s.handleDeleteProduct)

				r.Post("/policies", s.handleCreatePolicy)
				r.Patch("/policies/{id}", s.handleUpdatePolicy)
				r.Delete("/policies/{id}", s.handleDeletePolicy)
			})

			r.Group(func(r chi.Router) {
				r.Use(auth.RequireRole(store.RoleAdmin))

				r.Post("/users", s.handleCreateUser)
				r.Get("/users", s.handleListUsers)
				r.Get("/identities", s.handleIdentityReservations)
				r.Post("/identities/{identity_id}/{action}", s.handleAdminIdentityTransition)
				r.Get("/users/{id}", s.handleGetUser)
				r.Get("/users/{id}/identities", s.handleUserIdentities)
				r.Get("/users/{id}/related-accounts", s.handleRelatedAccounts)
				r.Post("/users/{id}/identities", s.handleAdminProvisionIdentity)
				r.Post("/users/{id}/sessions/revoke", s.handleAdminRevokeUserSessions)
				r.Delete("/users/{id}/identities/{identity_id}", s.handleAdminUnlinkIdentity)
				r.Patch("/users/{id}", s.handleUpdateUser)
				r.Patch("/users/{id}/password", s.handleSetUserPassword)
				r.Patch("/users/{id}/disable", s.handleDisableUser)
				r.Patch("/users/{id}/enable", s.handleEnableUser)
				r.Delete("/users/{id}", s.handleDeleteUser)

				r.Get("/api-tokens", s.handleListAPITokens)
				r.Post("/api-tokens", s.handleCreateAPIToken)
				r.Patch("/api-tokens/{id}/revoke", s.handleRevokeAPIToken)
				r.Delete("/api-tokens/{id}", s.handleDeleteAPIToken)

				r.Get("/audit-events", s.handleListAuditEvents)
			})
		})
	})

	if staticHandler != nil {
		r.NotFound(staticHandler.ServeHTTP)
		r.MethodNotAllowed(staticHandler.ServeHTTP)
	}

	return r
}

// MetricsHandler returns the Prometheus /metrics handler, or nil when metrics are disabled.
func (s *Server) MetricsHandler() http.Handler {
	if s.metrics == nil {
		return nil
	}
	return s.metrics.Handler()
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginResponse struct {
	User map[string]any `json:"user"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.LocalLoginEnabled {
		writeError(w, http.StatusForbidden, "local login is disabled")
		return
	}

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}

	userAgent := r.UserAgent()
	clientIP := s.clientIP.From(r)

	user, tokens, err := s.auth.Login(r.Context(), req.Email, req.Password, userAgent, clientIP)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	s.auth.SetSessionCookies(w, tokens)

	writeJSON(w, http.StatusOK, loginResponse{
		User: map[string]any{
			"id":            user.ID,
			"email":         user.Email,
			"name":          user.Name,
			"role":          user.Role,
			"auth_provider": user.AuthProvider,
			"has_password":  user.PasswordHash != nil,
		},
	})
}

// handleHealthz is the Kubernetes liveness probe. It must not check external
// dependencies: a failed database ping must not restart the process.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// handleReadyz is the Kubernetes readiness probe. It verifies that PostgreSQL
// is reachable before the pod receives traffic.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}

	w.WriteHeader(http.StatusOK)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeRequestBodyError(w http.ResponseWriter, _ *http.Request, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid request body")
}

func writeInternalError(w http.ResponseWriter, r *http.Request, err error, message string) {
	if errors.Is(err, context.DeadlineExceeded) {
		logging.FromContext(r.Context()).Warn(message, slog.Any("err", err))
		writeError(w, http.StatusGatewayTimeout, "request timeout")
		return
	}
	logging.FromContext(r.Context()).Error(message, slog.Any("err", err))
	writeError(w, http.StatusInternalServerError, message)
}

func writeStoreError(w http.ResponseWriter, err error, notFoundMessage string) bool {
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "resource is referenced by other records")
		return true
	}
	return false
}
