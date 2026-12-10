package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/logging"
	"github.com/alvarorg14/openlicensd/server/internal/maintenance"
	"github.com/alvarorg14/openlicensd/server/internal/ratelimit"
	"github.com/alvarorg14/openlicensd/server/internal/static"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/alvarorg14/openlicensd/server/internal/version"
)

func main() {
	if len(os.Args) > 1 {
		os.Exit(recoveryMain(os.Args[1:]))
	}
	bootstrapLogger := logging.NewDefault()
	slog.SetDefault(bootstrapLogger)

	cfg, err := config.Load()
	if err != nil {
		bootstrapLogger.Error("config load failed", slog.Any("err", err))
		os.Exit(1)
	}

	logger, err := logging.New(cfg.Log)
	if err != nil {
		bootstrapLogger.Error("logger init failed", slog.Any("err", err))
		os.Exit(1)
	}
	slog.SetDefault(logger)

	ctx := context.Background()
	st, err := store.NewWithPool(ctx, cfg.DatabaseURL, store.PoolConfig{
		MaxConns:                cfg.Database.MaxConns,
		MinConns:                cfg.Database.MinConns,
		MaxConnIdleMinutes:      cfg.Database.MaxConnIdleMinutes,
		StatementTimeoutSeconds: cfg.Database.StatementTimeoutSeconds,
	})
	if err != nil {
		logger.Error("store init failed", slog.Any("err", err))
		os.Exit(1)
	}
	defer st.Close()

	if err := store.BootstrapAdmin(ctx, st, cfg); err != nil {
		logger.Error("bootstrap admin failed", slog.Any("err", err))
		os.Exit(1)
	}

	if err := configureLegacyOIDC(ctx, st, cfg, logger); err != nil {
		logger.Error("authentication startup failed", slog.Any("err", err))
		os.Exit(1)
	}
	warnIfAdminUnavailable(ctx, st, cfg, logger)

	bgCtx, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()

	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				cleanupCtx, cancel := context.WithTimeout(bgCtx, 30*time.Second)
				var err error
				for {
					var count int64
					count, err = st.DeleteExpiredOIDCTransactions(cleanupCtx)
					if err != nil || count < store.OIDCTransactionCleanupBatchSize {
						break
					}
				}
				cancel()
				if err != nil && bgCtx.Err() == nil {
					logger.Warn("OIDC transaction cleanup failed", slog.Any("err", err))
				}
			}
		}
	}()

	if interval := cfg.SessionCleanupInterval(); interval > 0 {
		go maintenance.NewSessionCleaner(st, interval, logger).Run(bgCtx)
		logger.Info("session cleanup enabled", slog.Duration("interval", interval))
	} else {
		logger.Info("session cleanup disabled")
	}

	if cfg.AuditRetentionEnabled() {
		go maintenance.NewAuditEventPruner(st, cfg.AuditRetentionDays, cfg.AuditCleanupInterval(), logger).Run(bgCtx)
		logger.Info("audit event retention enabled",
			slog.Int("retention_days", cfg.AuditRetentionDays),
			slog.Duration("interval", cfg.AuditCleanupInterval()),
		)
	} else {
		logger.Info("audit event retention disabled")
	}

	srv, err := api.New(ctx, cfg, st, logger)
	if err != nil {
		logger.Error("api server init failed", slog.Any("err", err))
		os.Exit(1)
	}
	srv.StartBackground(bgCtx)
	ratelimit.LogStartup(logger, cfg.RateLimit)
	staticHandler := static.MustHandler()
	handler := srv.Router(staticHandler)

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.ReadTimeout(),
	}

	var metricsServer *http.Server
	if metricsHandler := srv.MetricsHandler(); metricsHandler != nil {
		metricsServer = &http.Server{
			Addr: cfg.Metrics.Addr,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/metrics" {
					http.NotFound(w, r)
					return
				}
				metricsHandler.ServeHTTP(w, r)
			}),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       cfg.ReadTimeout(),
		}
	}

	go func() {
		logger.Info("listening", slog.String("version", version.Version), slog.String("addr", cfg.Addr))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server failed", slog.Any("err", err))
			os.Exit(1)
		}
	}()

	if metricsServer != nil {
		go func() {
			logger.Info("metrics listening", slog.String("addr", cfg.Metrics.Addr))
			if err := metricsServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				logger.Error("metrics server failed", slog.Any("err", err))
				os.Exit(1)
			}
		}()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	sig := <-stop
	logger.Info("shutdown signal received", slog.String("signal", sig.String()))

	stopBackground()
	logger.Info("background tasks stopped")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", slog.Any("err", err))
		os.Exit(1)
	}
	if metricsServer != nil {
		if err := metricsServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("metrics shutdown failed", slog.Any("err", err))
			os.Exit(1)
		}
	}
	logger.Info("shutdown complete")
}

// warnIfAdminUnavailable distinguishes potential access from IdP reachability
// and from knowledge of a local password. It never blocks ordinary startup.
func warnIfAdminUnavailable(ctx context.Context, st *store.Store, cfg *config.Config, logger *slog.Logger) {
	count, err := st.CountUsers(ctx)
	if err != nil {
		logger.Warn("unable to assess administrative recovery", slog.Any("err", err))
		return
	}
	if count == 0 {
		return // A configured OIDC selector may provision the first administrator.
	}
	local := false
	if cfg.LocalLoginEnabled {
		local, err = st.HasUsableLocalAdminLogin(ctx)
		if err != nil {
			logger.Warn("unable to assess local administrative recovery", slog.Any("err", err))
			return
		}
	}
	issuers := make([]string, 0)
	for _, provider := range cfg.OIDC.EffectiveProviders() {
		issuers = append(issuers, provider.IssuerURL)
	}
	oidc, err := st.HasPotentialOIDCAdminLogin(ctx, issuers)
	if err != nil {
		logger.Warn("unable to assess OIDC administrative recovery", slog.Any("err", err))
		return
	}
	if !local && !oidc {
		logger.Warn("no potentially usable administrator authentication method found; use offline admin recovery if needed")
	}
}

// configureLegacyOIDC preserves local recovery when historical backfill fails.
func configureLegacyOIDC(ctx context.Context, st *store.Store, cfg *config.Config, logger *slog.Logger) error {
	count, migrationErr := st.MigrateLegacyOIDC(ctx, cfg.OIDC.LegacyIssuer)
	if migrationErr == nil {
		if count > 0 {
			logger.Info("legacy oidc identity migration completed", slog.String("issuer", cfg.OIDC.LegacyIssuer), slog.Int64("migrated_identities", count))
		}
		return nil
	}
	reason := "migration_failed"
	if errors.Is(migrationErr, store.ErrLegacyOIDCMigration) {
		reason = "legacy_issuer_required"
	}
	pending, countErr := st.LegacyOIDCPendingCount(ctx)
	if countErr != nil {
		logger.Warn("could not count pending legacy OIDC identities", slog.Any("err", countErr))
		logger.Error("OIDC authentication unavailable: legacy identity migration failed", slog.String("reason", reason), slog.Any("err", migrationErr))
	} else {
		logger.Error("OIDC authentication unavailable: legacy identity migration failed", slog.String("reason", reason), slog.Int64("pending_identities", pending), slog.Any("err", migrationErr))
	}
	localAvailable := false
	if cfg.LocalLoginEnabled {
		var err error
		localAvailable, err = st.HasUsableLocalLogin(ctx)
		if err != nil {
			return fmt.Errorf("check local recovery login: %w", err)
		}
	}
	if !localAvailable {
		return fmt.Errorf("OIDC unavailable and no usable local login; configure the historical issuer or enable a recovery administrator: %w", migrationErr)
	}
	cfg.OIDC.Enabled = false
	if cfg.OIDC.RevokeSessionsOnProviderDisable {
		logger.Warn("provider-disable session revocation suspended while historical migration is unavailable")
		cfg.OIDC.RevokeSessionsOnProviderDisable = false
	}
	return nil
}
