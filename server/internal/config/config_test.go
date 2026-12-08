package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/config"
)

func TestLoadHarborDisabledByDefault(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_HARBOR_ENABLED", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Harbor.Enabled {
		t.Fatalf("expected harbor to be disabled by default")
	}
}

func TestLoadHarborEnabledRequiresConfig(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_HARBOR_ENABLED", "true")
	t.Setenv("OPENLICENSD_HARBOR_URL", "")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_USERNAME", "")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_PASSWORD", "")
	t.Setenv("OPENLICENSD_HARBOR_PROJECTS", "")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when harbor enabled without required config")
	}
}

func TestLoadHarborEnabledParsesProjects(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_HARBOR_ENABLED", "true")
	t.Setenv("OPENLICENSD_HARBOR_URL", "https://harbor.example.com")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_USERNAME", "admin")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_PASSWORD", "secret")
	t.Setenv("OPENLICENSD_HARBOR_PROJECTS", "project-a, project-b")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Harbor.Enabled {
		t.Fatalf("expected harbor enabled")
	}
	if len(cfg.Harbor.Projects) != 2 || cfg.Harbor.Projects[0] != "project-a" || cfg.Harbor.Projects[1] != "project-b" {
		t.Fatalf("projects=%v", cfg.Harbor.Projects)
	}
	if cfg.Harbor.RobotDurationDays != 1 {
		t.Fatalf("duration=%d want 1", cfg.Harbor.RobotDurationDays)
	}
	if cfg.Harbor.RobotNamePrefix != "openlicensd" {
		t.Fatalf("prefix=%q", cfg.Harbor.RobotNamePrefix)
	}
}

func TestLoadHarborEnabledInvalidDuration(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_HARBOR_ENABLED", "true")
	t.Setenv("OPENLICENSD_HARBOR_URL", "https://harbor.example.com")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_USERNAME", "admin")
	t.Setenv("OPENLICENSD_HARBOR_ADMIN_PASSWORD", "secret")
	t.Setenv("OPENLICENSD_HARBOR_PROJECTS", "project-a")
	t.Setenv("OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid duration")
	}
}

func TestLoadHarborBoolParsing(t *testing.T) {
	t.Run("true", func(t *testing.T) {
		setRequiredDatabaseEnv(t)
		t.Setenv("OPENLICENSD_HARBOR_ENABLED", "true")
		t.Setenv("OPENLICENSD_HARBOR_URL", "https://harbor.example.com")
		t.Setenv("OPENLICENSD_HARBOR_ADMIN_USERNAME", "admin")
		t.Setenv("OPENLICENSD_HARBOR_ADMIN_PASSWORD", "secret")
		t.Setenv("OPENLICENSD_HARBOR_PROJECTS", "myproject")

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		if !cfg.Harbor.Enabled {
			t.Fatalf("enabled=false want true")
		}
	})

	t.Run("false", func(t *testing.T) {
		setRequiredDatabaseEnv(t)
		t.Setenv("OPENLICENSD_HARBOR_ENABLED", "false")

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		if cfg.Harbor.Enabled {
			t.Fatalf("enabled=true want false")
		}
	})
}

func TestLoadSessionDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_COOKIE_SECURE", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.SessionTTLHours != 24 {
		t.Fatalf("session ttl=%d want 24", cfg.SessionTTLHours)
	}
	if cfg.SessionCleanupIntervalMinutes != 60 {
		t.Fatalf("session cleanup interval=%d want 60", cfg.SessionCleanupIntervalMinutes)
	}
	if cfg.SessionCleanupInterval() != 60*time.Minute {
		t.Fatalf("session cleanup interval duration=%s want 1h0m0s", cfg.SessionCleanupInterval())
	}
	if !cfg.CookieSecure {
		t.Fatalf("cookie secure=false want true")
	}
	if cfg.BootstrapAdmin.Name != "Administrator" {
		t.Fatalf("bootstrap name=%q", cfg.BootstrapAdmin.Name)
	}
}

func TestLoadSessionCleanupDisabled(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES", "0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.SessionCleanupIntervalMinutes != 0 {
		t.Fatalf("session cleanup interval=%d want 0", cfg.SessionCleanupIntervalMinutes)
	}
	if cfg.SessionCleanupInterval() != 0 {
		t.Fatalf("session cleanup interval duration=%s want 0", cfg.SessionCleanupInterval())
	}
}

func TestLoadSessionCleanupInvalidInterval(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for negative session cleanup interval")
	}
}

func TestLoadAuditRetentionDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.AuditRetentionDays != 0 {
		t.Fatalf("audit retention days=%d want 0", cfg.AuditRetentionDays)
	}
	if cfg.AuditCleanupIntervalMinutes != 1440 {
		t.Fatalf("audit cleanup interval=%d want 1440", cfg.AuditCleanupIntervalMinutes)
	}
	if cfg.AuditRetention() != 0 {
		t.Fatalf("audit retention duration=%s want 0", cfg.AuditRetention())
	}
	if cfg.AuditCleanupInterval() != 24*time.Hour {
		t.Fatalf("audit cleanup interval duration=%s want 24h0m0s", cfg.AuditCleanupInterval())
	}
	if cfg.AuditRetentionEnabled() {
		t.Fatal("expected audit retention disabled by default")
	}
}

func TestLoadAuditRetentionEnabled(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_AUDIT_RETENTION_DAYS", "90")
	t.Setenv("OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES", "60")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.AuditRetentionDays != 90 {
		t.Fatalf("audit retention days=%d want 90", cfg.AuditRetentionDays)
	}
	if cfg.AuditCleanupIntervalMinutes != 60 {
		t.Fatalf("audit cleanup interval=%d want 60", cfg.AuditCleanupIntervalMinutes)
	}
	if cfg.AuditRetention() != 90*24*time.Hour {
		t.Fatalf("audit retention duration=%s want 2160h0m0s", cfg.AuditRetention())
	}
	if !cfg.AuditRetentionEnabled() {
		t.Fatal("expected audit retention enabled")
	}
}

func TestLoadAuditRetentionRequiresCleanupInterval(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_AUDIT_RETENTION_DAYS", "30")
	t.Setenv("OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when audit retention set without cleanup interval")
	}
}

func TestLoadAuditRetentionInvalidDays(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_AUDIT_RETENTION_DAYS", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for negative audit retention days")
	}
}

func TestLoadOIDCDisabledByDefault(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_OIDC_ENABLED", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.OIDC.Enabled {
		t.Fatalf("expected oidc disabled by default")
	}
	if !cfg.LocalLoginEnabled {
		t.Fatalf("expected local login enabled by default")
	}
}

func TestLoadOIDCEnabledRequiresConfig(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_OIDC_ENABLED", "true")
	t.Setenv("OPENLICENSD_OIDC_ISSUER_URL", "")
	t.Setenv("OPENLICENSD_OIDC_CLIENT_ID", "")
	t.Setenv("OPENLICENSD_OIDC_CLIENT_SECRET", "")
	t.Setenv("OPENLICENSD_OIDC_REDIRECT_URL", "")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when oidc enabled without required config")
	}
}

func TestLoadOIDCDefaultScopes(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_OIDC_ENABLED", "true")
	t.Setenv("OPENLICENSD_OIDC_ISSUER_URL", "https://issuer.example.com")
	t.Setenv("OPENLICENSD_OIDC_CLIENT_ID", "client-id")
	t.Setenv("OPENLICENSD_OIDC_CLIENT_SECRET", "client-secret")
	t.Setenv("OPENLICENSD_OIDC_REDIRECT_URL", "https://app.example.com/api/v1/auth/oidc/callback")
	t.Setenv("OPENLICENSD_OIDC_SCOPES", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(cfg.OIDC.Scopes) != 3 || cfg.OIDC.Scopes[0] != "openid" {
		t.Fatalf("scopes=%v", cfg.OIDC.Scopes)
	}
}

func TestLoadLocalLoginDisabledWithoutOIDCFails(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_LOCAL_LOGIN_ENABLED", "false")
	t.Setenv("OPENLICENSD_OIDC_ENABLED", "false")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when all login methods disabled")
	}
}

func TestOIDCIsAdminEmail(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_OIDC_ADMIN_EMAILS", "Admin@Example.com")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.OIDC.IsAdminEmail("admin@example.com") {
		t.Fatalf("expected admin email match")
	}
	if cfg.OIDC.IsAdminEmail("other@example.com") {
		t.Fatalf("unexpected admin email match")
	}
}

func TestLoadRateLimitDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_ENABLED", "")
	t.Setenv("OPENLICENSD_TRUSTED_PROXIES", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.RateLimit.Enabled {
		t.Fatalf("expected rate limiting enabled by default")
	}
	if cfg.RateLimit.PublicPerMinute != 600 {
		t.Fatalf("public per minute=%d want 600", cfg.RateLimit.PublicPerMinute)
	}
	if cfg.RateLimit.PublicBurst != 60 {
		t.Fatalf("public burst=%d want 60", cfg.RateLimit.PublicBurst)
	}
	if cfg.RateLimit.LoginPerMinute != 30 {
		t.Fatalf("login per minute=%d want 30", cfg.RateLimit.LoginPerMinute)
	}
	if cfg.RateLimit.LoginBurst != 10 {
		t.Fatalf("login burst=%d want 10", cfg.RateLimit.LoginBurst)
	}
	if cfg.RateLimit.AuthenticatedPerMinute != 300 {
		t.Fatalf("authenticated per minute=%d want 300", cfg.RateLimit.AuthenticatedPerMinute)
	}
	if cfg.RateLimit.AuthenticatedBurst != 60 {
		t.Fatalf("authenticated burst=%d want 60", cfg.RateLimit.AuthenticatedBurst)
	}
	if cfg.RateLimit.IdleMinutes != 10 {
		t.Fatalf("idle minutes=%d want 10", cfg.RateLimit.IdleMinutes)
	}
	if cfg.RateLimit.Backend != "memory" {
		t.Fatalf("backend=%q want memory", cfg.RateLimit.Backend)
	}
	if !cfg.RateLimit.FailOpen {
		t.Fatalf("expected rate limit fail-open by default")
	}
}

func TestLoadRateLimitFailOpenOverride(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_FAIL_OPEN", "false")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RateLimit.FailOpen {
		t.Fatalf("expected rate limit fail-open disabled")
	}
}

func TestLoadRateLimitBackendPostgres(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_BACKEND", "postgres")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RateLimit.Backend != "postgres" {
		t.Fatalf("backend=%q want postgres", cfg.RateLimit.Backend)
	}
}

func TestLoadRateLimitInvalidBackend(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_BACKEND", "redis")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid rate limit backend")
	}
}

func TestLoadRateLimitInvalidAuthenticatedBurst(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_ENABLED", "true")
	t.Setenv("OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid authenticated burst")
	}
}

func TestLoadRateLimitInvalidPublicBurst(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_RATE_LIMIT_ENABLED", "true")
	t.Setenv("OPENLICENSD_RATE_LIMIT_PUBLIC_BURST", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid public burst")
	}
}

func TestLoadTrustedProxiesInvalidEntry(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_TRUSTED_PROXIES", "not-an-ip")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid trusted proxy")
	}
}

func TestLoadTrustedProxiesParsesCSV(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_TRUSTED_PROXIES", "10.0.0.0/8, 10.1.2.3")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("trusted proxies=%v", cfg.TrustedProxies)
	}
	if cfg.TrustedProxies[0] != "10.0.0.0/8" || cfg.TrustedProxies[1] != "10.1.2.3" {
		t.Fatalf("trusted proxies=%v", cfg.TrustedProxies)
	}
}

func TestLoadLogDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_LOG_LEVEL", "")
	t.Setenv("OPENLICENSD_LOG_FORMAT", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Log.Level != "info" {
		t.Fatalf("log level=%q", cfg.Log.Level)
	}
	if cfg.Log.Format != "json" {
		t.Fatalf("log format=%q", cfg.Log.Format)
	}
}

func TestLoadLogInvalidLevel(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_LOG_LEVEL", "trace")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid log level")
	}
}

func TestLoadLogInvalidFormat(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_LOG_FORMAT", "xml")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for invalid log format")
	}
}

func TestLoadMetricsDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_METRICS_ENABLED", "")
	t.Setenv("OPENLICENSD_METRICS_ADDR", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Metrics.Enabled {
		t.Fatalf("expected metrics enabled by default")
	}
	if cfg.Metrics.Addr != ":9090" {
		t.Fatalf("metrics addr=%q want :9090", cfg.Metrics.Addr)
	}
}

func TestLoadMetricsDisabled(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_METRICS_ENABLED", "false")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Metrics.Enabled {
		t.Fatalf("expected metrics disabled")
	}
}

func TestLoadMetricsEmptyAddr(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_METRICS_ENABLED", "true")
	t.Setenv("OPENLICENSD_METRICS_ADDR", "   ")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for empty metrics addr")
	}
}

func TestLoadMetricsAddrEqualsAPIAddr(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_ADDR", ":8080")
	t.Setenv("OPENLICENSD_METRICS_ENABLED", "true")
	t.Setenv("OPENLICENSD_METRICS_ADDR", ":8080")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when metrics addr equals API addr")
	}
}

func TestLoadDatabaseDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONNS", "")
	t.Setenv("OPENLICENSD_DATABASE_MIN_CONNS", "")
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES", "")
	t.Setenv("OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Database.MaxConns != 0 {
		t.Fatalf("max conns=%d want 0", cfg.Database.MaxConns)
	}
	if cfg.Database.MinConns != 0 {
		t.Fatalf("min conns=%d want 0", cfg.Database.MinConns)
	}
	if cfg.Database.MaxConnIdleMinutes != 0 {
		t.Fatalf("idle minutes=%d want 0", cfg.Database.MaxConnIdleMinutes)
	}
	if cfg.Database.StatementTimeoutSeconds != 0 {
		t.Fatalf("statement timeout=%d want 0", cfg.Database.StatementTimeoutSeconds)
	}
}

func TestLoadDatabaseOverrides(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONNS", "20")
	t.Setenv("OPENLICENSD_DATABASE_MIN_CONNS", "2")
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES", "15")
	t.Setenv("OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS", "60")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Database.MaxConns != 20 {
		t.Fatalf("max conns=%d want 20", cfg.Database.MaxConns)
	}
	if cfg.Database.MinConns != 2 {
		t.Fatalf("min conns=%d want 2", cfg.Database.MinConns)
	}
	if cfg.Database.MaxConnIdleMinutes != 15 {
		t.Fatalf("idle minutes=%d want 15", cfg.Database.MaxConnIdleMinutes)
	}
	if cfg.Database.StatementTimeoutSeconds != 60 {
		t.Fatalf("statement timeout=%d want 60", cfg.Database.StatementTimeoutSeconds)
	}
}

func TestLoadDatabaseNegativeMaxConns(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONNS", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for negative max conns")
	}
}

func TestLoadDatabaseMinExceedsMax(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_DATABASE_MAX_CONNS", "5")
	t.Setenv("OPENLICENSD_DATABASE_MIN_CONNS", "10")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error when min conns exceeds max conns")
	}
}

func TestLoadRequestTimeoutDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequestTimeoutSeconds != 30 {
		t.Fatalf("request timeout=%d want 30", cfg.RequestTimeoutSeconds)
	}
	if cfg.RequestTimeout() != 30*time.Second {
		t.Fatalf("request timeout duration=%s want 30s", cfg.RequestTimeout())
	}
}

func TestLoadRequestTimeoutOverride(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "45")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequestTimeoutSeconds != 45 {
		t.Fatalf("request timeout=%d want 45", cfg.RequestTimeoutSeconds)
	}
}

func TestLoadRequestTimeoutDisabled(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequestTimeoutSeconds != 0 {
		t.Fatalf("request timeout=%d want 0", cfg.RequestTimeoutSeconds)
	}
	if cfg.RequestTimeout() != 0 {
		t.Fatalf("request timeout duration=%s want 0", cfg.RequestTimeout())
	}
}

func TestLoadRequestTimeoutNegative(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for negative request timeout")
	}
}

func TestLoadRequestBodyMaxBytesDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_BODY_MAX_BYTES", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequestBodyMaxBytes != 1048576 {
		t.Fatalf("request body max bytes=%d want 1048576", cfg.RequestBodyMaxBytes)
	}
}

func TestLoadRequestBodyMaxBytesOverride(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_BODY_MAX_BYTES", "2048")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RequestBodyMaxBytes != 2048 {
		t.Fatalf("request body max bytes=%d want 2048", cfg.RequestBodyMaxBytes)
	}
}

func TestLoadRequestBodyMaxBytesInvalid(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_BODY_MAX_BYTES", "0")

	_, err := config.Load()
	if err == nil {
		t.Fatalf("expected error for zero request body max bytes")
	}
}

func TestReadTimeoutDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.ReadTimeout() != 40*time.Second {
		t.Fatalf("read timeout=%s want 40s", cfg.ReadTimeout())
	}
}

func TestReadTimeoutWhenRequestTimeoutDisabled(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", "0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.ReadTimeout() != 60*time.Second {
		t.Fatalf("read timeout=%s want 60s", cfg.ReadTimeout())
	}
}

func TestLoadInvalidBoolEnv(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_LOCAL_LOGIN_ENABLED", "no")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error for invalid boolean env value")
	}
	if !strings.Contains(err.Error(), "OPENLICENSD_LOCAL_LOGIN_ENABLED") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "must be a boolean") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadInvalidIntEnv(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_SESSION_TTL_HOURS", "abc")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error for invalid integer env value")
	}
	if !strings.Contains(err.Error(), "OPENLICENSD_SESSION_TTL_HOURS") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "must be an integer") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadInvalidDatabasePortEnv(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_DATABASE_PORT", "notaport")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error for invalid database port env value")
	}
	if !strings.Contains(err.Error(), "OPENLICENSD_DATABASE_PORT") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "must be an integer") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestEntraOIDCConfiguration(t *testing.T) {
	tenant := "00000000-0000-4000-8000-000000000001"
	cases := []struct {
		name, provider, policy, authority, tenantID, issuer, role, objectIDs string
		valid                                                                bool
	}{
		{"valid", "entra", "trusted_issuer", "none", tenant, "https://login.microsoftonline.com/" + tenant + "/v2.0", "viewer", "", true},
		{"common", "entra", "trusted_issuer", "none", tenant, "https://login.microsoftonline.com/common/v2.0", "viewer", "", false},
		{"admin default", "entra", "trusted_issuer", "none", tenant, "https://login.microsoftonline.com/" + tenant + "/v2.0", "admin", "", false},
		{"generic trusted", "generic", "trusted_issuer", "none", "", "https://example.com", "viewer", "", false},
		{"bad object id", "entra", "trusted_issuer", "none", tenant, "https://login.microsoftonline.com/" + tenant + "/v2.0", "viewer", "bad", false},
		{"entra email trust", "entra", "trusted_issuer", "provider_verified", tenant, "https://login.microsoftonline.com/" + tenant + "/v2.0", "viewer", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			for k, v := range map[string]string{"OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_PROVIDER_TYPE": tc.provider, "OPENLICENSD_OIDC_IDENTITY_POLICY": tc.policy, "OPENLICENSD_OIDC_EMAIL_AUTHORITY": tc.authority, "OPENLICENSD_OIDC_TENANT_ID": tc.tenantID, "OPENLICENSD_OIDC_ISSUER_URL": tc.issuer, "OPENLICENSD_OIDC_CLIENT_ID": "client", "OPENLICENSD_OIDC_CLIENT_SECRET": "secret", "OPENLICENSD_OIDC_REDIRECT_URL": "https://example.com/api/v1/auth/oidc/callback", "OPENLICENSD_OIDC_DEFAULT_ROLE": tc.role, "OPENLICENSD_OIDC_ADMIN_OBJECT_IDS": tc.objectIDs} {
				t.Setenv(k, v)
			}
			_, err := config.Load()
			if (err == nil) != tc.valid {
				t.Fatalf("Load error = %v", err)
			}
		})
	}
}

func TestNamedOIDCProviders(t *testing.T) {
	setRequiredDatabaseEnv(t)
	t.Setenv("OPENLICENSD_OIDC_ENABLED", "true")
	t.Setenv("OPENLICENSD_OIDC_PROVIDERS", "first,second,disabled")
	t.Setenv("OPENLICENSD_OIDC_LEGACY_ISSUER", "https://historical.example")
	for _, id := range []string{"FIRST", "SECOND"} {
		t.Setenv("OPENLICENSD_OIDC_"+id+"_ISSUER_URL", "https://"+strings.ToLower(id)+".example")
		t.Setenv("OPENLICENSD_OIDC_"+id+"_CLIENT_ID", "client-"+id)
		t.Setenv("OPENLICENSD_OIDC_"+id+"_CLIENT_SECRET", "secret-"+id)
		t.Setenv("OPENLICENSD_OIDC_"+id+"_REDIRECT_URL", "https://app.example/api/v1/auth/oidc/"+strings.ToLower(id)+"/callback")
	}
	t.Setenv("OPENLICENSD_OIDC_DISABLED_ENABLED", "false")
	t.Setenv("OPENLICENSD_OIDC_FIRST_ROLE_MAPPING_CLAIM", "roles")
	t.Setenv("OPENLICENSD_OIDC_FIRST_ROLE_MAPPING", `{"privileged":"admin"}`)
	t.Setenv("OPENLICENSD_OIDC_SECOND_ROLE_MAPPING_CLAIM", "groups")
	t.Setenv("OPENLICENSD_OIDC_SECOND_ROLE_MAPPING", `{"privileged":"viewer"}`)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OIDC.LegacyIssuer != "https://historical.example" {
		t.Fatal("legacy issuer not retained")
	}
	providers := cfg.OIDC.EffectiveProviders()
	if len(providers) != 2 || providers[0].ID != "first" || providers[1].ID != "second" || providers[0].ClientSecret == providers[1].ClientSecret {
		t.Fatalf("providers: %+v", providers)
	}
	if providers[0].RoleMappingClaim != "roles" || providers[0].RoleMapping["privileged"] != "admin" || providers[1].RoleMappingClaim != "groups" || providers[1].RoleMapping["privileged"] != "viewer" {
		t.Fatalf("provider authorization policies crossed: %+v", providers)
	}
	t.Setenv("OPENLICENSD_OIDC_ISSUER_URL", "https://legacy.example")
	if _, err = config.Load(); err == nil || !strings.Contains(err.Error(), "cannot be combined with legacy OIDC setting ISSUER_URL") {
		t.Fatalf("mixed configuration error is not actionable: %v", err)
	}
	t.Setenv("OPENLICENSD_OIDC_ISSUER_URL", "")
	t.Setenv("OPENLICENSD_OIDC_PROVIDERS", "first,first")
	if _, err = config.Load(); err == nil {
		t.Fatal("duplicate ID accepted")
	}
	t.Setenv("OPENLICENSD_OIDC_PROVIDERS", "default")
	if _, err = config.Load(); err == nil {
		t.Fatal("reserved ID accepted")
	}
	t.Setenv("OPENLICENSD_OIDC_PROVIDERS", "first,second")
	t.Setenv("OPENLICENSD_OIDC_SECOND_ISSUER_URL", "https://first.example")
	if _, err = config.Load(); err == nil {
		t.Fatal("duplicate issuer accepted")
	}
	t.Setenv("OPENLICENSD_OIDC_SECOND_ISSUER_URL", "https://second.example")
	t.Setenv("OPENLICENSD_OIDC_SECOND_REDIRECT_URL", "https://app.example/api/v1/auth/oidc/first/callback")
	if _, err = config.Load(); err == nil {
		t.Fatal("wrong callback path accepted")
	}
}

func TestOIDCAuthorizationConfig(t *testing.T) {
	setRequiredDatabaseEnv(t)
	for k, v := range map[string]string{
		"OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_ISSUER_URL": "https://idp.example",
		"OPENLICENSD_OIDC_CLIENT_ID": "client", "OPENLICENSD_OIDC_CLIENT_SECRET": "secret",
		"OPENLICENSD_OIDC_REDIRECT_URL":       "https://app.example/api/v1/auth/oidc/callback",
		"OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM": "roles", "OPENLICENSD_OIDC_ROLE_MAPPING": `{"admin-role":"admin"}`,
		"OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM": "groups", "OPENLICENSD_OIDC_ACCESS_ALLOWED_VALUES": "one,two",
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil || cfg.OIDC.RoleMapping["admin-role"] != "admin" || len(cfg.OIDC.AccessAllowedValues) != 2 {
		t.Fatalf("valid config rejected: %+v %v", cfg, err)
	}
	for _, tc := range []struct{ key, value string }{
		{"OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM", "email"},
		{"OPENLICENSD_OIDC_ROLE_MAPPING", `{"x":"superuser"}`},
		{"OPENLICENSD_OIDC_ROLE_MAPPING", `not-json`},
		{"OPENLICENSD_OIDC_ROLE_MAPPING", `{}`},
		{"OPENLICENSD_OIDC_ROLE_SYNC", "always"},
		{"OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM", "preferred_username"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := config.Load(); err == nil {
				t.Fatal("invalid authorization config accepted")
			}
		})
	}
}

func TestOIDCHardenedConfiguration(t *testing.T) {
	cases := []struct {
		name, key, value string
		valid            bool
	}{
		{"private issuer", "OPENLICENSD_OIDC_ISSUER_URL", "https://idp.internal.example/realms/license/", true},
		{"loopback development issuer", "OPENLICENSD_OIDC_ISSUER_URL", "http://127.0.0.1:8081/issuer", true},
		{"insecure remote issuer", "OPENLICENSD_OIDC_ISSUER_URL", "http://idp.example/issuer", false},
		{"issuer credentials", "OPENLICENSD_OIDC_ISSUER_URL", "https://user:pass@idp.example", false},
		{"issuer query", "OPENLICENSD_OIDC_ISSUER_URL", "https://idp.example?x=y", false},
		{"issuer fragment", "OPENLICENSD_OIDC_ISSUER_URL", "https://idp.example/#fragment", false},
		{"generic microsoft bypass", "OPENLICENSD_OIDC_ISSUER_URL", "https://login.microsoftonline.com/common/v2.0", false},
		{"generic microsoft trailing dot", "OPENLICENSD_OIDC_ISSUER_URL", "https://login.microsoftonline.com./common/v2.0", false},
		{"valid loopback redirect", "OPENLICENSD_OIDC_REDIRECT_URL", "http://localhost:8080/api/v1/auth/oidc/callback", true},
		{"remote http redirect", "OPENLICENSD_OIDC_REDIRECT_URL", "http://app.example/api/v1/auth/oidc/callback", false},
		{"wrong callback", "OPENLICENSD_OIDC_REDIRECT_URL", "https://app.example/callback", false},
		{"encoded callback", "OPENLICENSD_OIDC_REDIRECT_URL", "https://app.example/api/v1/auth/oidc/%63allback", false},
		{"redirect query", "OPENLICENSD_OIDC_REDIRECT_URL", "https://app.example/api/v1/auth/oidc/callback?x=1", false},
		{"missing openid", "OPENLICENSD_OIDC_SCOPES", "profile,email", false},
		{"duplicate scope", "OPENLICENSD_OIDC_SCOPES", "openid,openid", false},
		{"empty scope", "OPENLICENSD_OIDC_SCOPES", "openid,", false},
		{"invalid scope", "OPENLICENSD_OIDC_SCOPES", "openid,bad scope", false},
		{"unauthoritative email", "OPENLICENSD_OIDC_ADMIN_EMAILS", "admin@example.com", false},
		{"empty subject selector", "OPENLICENSD_OIDC_ADMIN_SUBJECTS", "user, ", false},
		{"duplicate subject", "OPENLICENSD_OIDC_ADMIN_SUBJECTS", "same,same", false},
		{"case sensitive subjects", "OPENLICENSD_OIDC_ADMIN_SUBJECTS", "Subject,subject", true},
		{"oversized subject", "OPENLICENSD_OIDC_ADMIN_SUBJECTS", strings.Repeat("a", 256), false},
		{"invalid tenant", "OPENLICENSD_OIDC_TENANT_ID", "not-a-uuid", false},
		{"unauthoritative linking", "OPENLICENSD_OIDC_AUTO_LINK_BY_EMAIL", "true", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			for key, value := range map[string]string{
				"OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_ISSUER_URL": "https://idp.example", "OPENLICENSD_OIDC_CLIENT_ID": "client", "OPENLICENSD_OIDC_CLIENT_SECRET": "secret", "OPENLICENSD_OIDC_REDIRECT_URL": "https://app.example/api/v1/auth/oidc/callback",
			} {
				t.Setenv(key, value)
			}
			t.Setenv(tc.key, tc.value)
			_, err := config.Load()
			if (err == nil) != tc.valid {
				t.Fatalf("Load error = %v, valid = %v", err, tc.valid)
			}
		})
	}
}

func TestOIDCAdminEmailSelectors(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{{"admin@example.com", true}, {"not-an-email", false}, {"admin@example.com,ADMIN@example.com", false}, {"admin@example.com,", false}} {
		t.Run(tc.value, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			for key, value := range map[string]string{"OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_ISSUER_URL": "https://idp.example", "OPENLICENSD_OIDC_CLIENT_ID": "client", "OPENLICENSD_OIDC_CLIENT_SECRET": "secret", "OPENLICENSD_OIDC_REDIRECT_URL": "https://app.example/api/v1/auth/oidc/callback", "OPENLICENSD_OIDC_EMAIL_AUTHORITY": "provider_verified", "OPENLICENSD_OIDC_ADMIN_EMAILS": tc.value} {
				t.Setenv(key, value)
			}
			_, err := config.Load()
			if (err == nil) != tc.valid {
				t.Fatalf("Load error = %v", err)
			}
		})
	}
}

func TestOIDCReservedProviderID(t *testing.T) {
	for _, id := range []string{"default", "login", "callback", "provider"} {
		t.Run(id, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			t.Setenv("OPENLICENSD_OIDC_ENABLED", "true")
			t.Setenv("OPENLICENSD_OIDC_PROVIDERS", id)
			if _, err := config.Load(); err == nil {
				t.Fatalf("reserved provider %q accepted", id)
			}
		})
	}
}

func TestGoogleAuthorityCannotBeWeakened(t *testing.T) {
	for _, provider := range []string{"google", "generic"} {
		t.Run(provider, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			for key, value := range map[string]string{"OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_PROVIDER_TYPE": provider, "OPENLICENSD_OIDC_ISSUER_URL": "https://accounts.google.com", "OPENLICENSD_OIDC_EMAIL_AUTHORITY": "provider_verified", "OPENLICENSD_OIDC_CLIENT_ID": "client", "OPENLICENSD_OIDC_CLIENT_SECRET": "secret", "OPENLICENSD_OIDC_REDIRECT_URL": "https://app.example/api/v1/auth/oidc/callback"} {
				t.Setenv(key, value)
			}
			if _, err := config.Load(); err == nil {
				t.Fatal("generic authority accepted for Google issuer")
			}
		})
	}
}
