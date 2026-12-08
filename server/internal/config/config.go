package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type HarborConfig struct {
	Enabled            bool
	URL                string
	AdminUsername      string
	AdminPassword      string
	Projects           []string
	RobotDurationDays  int
	RobotNamePrefix    string
	InsecureSkipVerify bool
	Debug              bool
}

type OIDCConfig struct {
	ID                                                     string
	Providers                                              []OIDCConfig
	ProviderType, IdentityPolicy, EmailAuthority, TenantID string
	AdminSubjects, AdminObjectIDs                          []string
	RoleSync, RoleMappingClaim, AccessPolicyClaim          string
	RoleMapping                                            map[string]string
	AccessAllowedValues                                    []string
	AutoProvision, AutoLinkByEmail                         bool
	RevokeSessionsOnProviderDisable                        bool
	LegacyIssuer                                           string
	Enabled                                                bool
	IssuerURL                                              string
	ClientID                                               string
	ClientSecret                                           string
	RedirectURL                                            string
	Scopes                                                 []string
	DefaultRole                                            string
	ProviderName                                           string
	AdminEmails                                            []string
}

type BootstrapAdminConfig struct {
	Email        string
	Name         string
	PasswordHash string
}

type RateLimitConfig struct {
	Enabled                bool
	Backend                string
	FailOpen               bool
	PublicPerMinute        int
	PublicBurst            int
	LoginPerMinute         int
	LoginBurst             int
	AuthenticatedPerMinute int
	AuthenticatedBurst     int
	IdleMinutes            int
}

type LogConfig struct {
	Level  string
	Format string
}

type MetricsConfig struct {
	Enabled bool
	Addr    string
}

type DatabaseConfig struct {
	Host                    string
	Port                    int
	User                    string
	Password                string
	Name                    string
	SSLMode                 string
	Options                 string
	MaxConns                int
	MinConns                int
	MaxConnIdleMinutes      int
	StatementTimeoutSeconds int
}

type Config struct {
	Addr                          string
	DatabaseURL                   string
	Database                      DatabaseConfig
	BootstrapAdmin                BootstrapAdminConfig
	RequestTimeoutSeconds         int
	RequestBodyMaxBytes           int
	SessionTTLHours               int
	SessionMaxLifetimeHours       int
	SessionCleanupIntervalMinutes int
	AuditRetentionDays            int
	AuditCleanupIntervalMinutes   int
	CookieSecure                  bool
	LocalLoginEnabled             bool
	TrustedProxies                []string
	Log                           LogConfig
	Metrics                       MetricsConfig
	RateLimit                     RateLimitConfig
	Harbor                        HarborConfig
	OIDC                          OIDCConfig
}

func Load() (*Config, error) {
	env := newEnvReader()
	database := loadDatabaseConfig(env)

	cfg := &Config{
		Addr:     getEnv("OPENLICENSD_ADDR", ":8080"),
		Database: database,
		BootstrapAdmin: BootstrapAdminConfig{
			Email:        os.Getenv("OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL"),
			Name:         getEnv("OPENLICENSD_BOOTSTRAP_ADMIN_NAME", "Administrator"),
			PasswordHash: os.Getenv("OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH"),
		},
		RequestTimeoutSeconds:         env.intEnv("OPENLICENSD_REQUEST_TIMEOUT_SECONDS", 30),
		RequestBodyMaxBytes:           env.intEnv("OPENLICENSD_REQUEST_BODY_MAX_BYTES", 1048576),
		SessionTTLHours:               env.intEnv("OPENLICENSD_SESSION_TTL_HOURS", 24),
		SessionMaxLifetimeHours:       env.intEnv("OPENLICENSD_SESSION_MAX_LIFETIME_HOURS", 168),
		SessionCleanupIntervalMinutes: env.intEnv("OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES", 60),
		AuditRetentionDays:            env.intEnv("OPENLICENSD_AUDIT_RETENTION_DAYS", 0),
		AuditCleanupIntervalMinutes:   env.intEnv("OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES", 1440),
		CookieSecure:                  env.boolEnv("OPENLICENSD_COOKIE_SECURE", true),
		LocalLoginEnabled:             env.boolEnv("OPENLICENSD_LOCAL_LOGIN_ENABLED", true),
		TrustedProxies:                parseCSV(os.Getenv("OPENLICENSD_TRUSTED_PROXIES")),
		Log: LogConfig{
			Level:  getEnv("OPENLICENSD_LOG_LEVEL", "info"),
			Format: getEnv("OPENLICENSD_LOG_FORMAT", "json"),
		},
		Metrics: MetricsConfig{
			Enabled: env.boolEnv("OPENLICENSD_METRICS_ENABLED", true),
			Addr:    getEnv("OPENLICENSD_METRICS_ADDR", ":9090"),
		},
		RateLimit: RateLimitConfig{
			Enabled:                env.boolEnv("OPENLICENSD_RATE_LIMIT_ENABLED", true),
			Backend:                getEnv("OPENLICENSD_RATE_LIMIT_BACKEND", "memory"),
			FailOpen:               env.boolEnv("OPENLICENSD_RATE_LIMIT_FAIL_OPEN", true),
			PublicPerMinute:        env.intEnv("OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE", 600),
			PublicBurst:            env.intEnv("OPENLICENSD_RATE_LIMIT_PUBLIC_BURST", 60),
			LoginPerMinute:         env.intEnv("OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE", 30),
			LoginBurst:             env.intEnv("OPENLICENSD_RATE_LIMIT_LOGIN_BURST", 10),
			AuthenticatedPerMinute: env.intEnv("OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE", 300),
			AuthenticatedBurst:     env.intEnv("OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST", 60),
			IdleMinutes:            env.intEnv("OPENLICENSD_RATE_LIMIT_IDLE_MINUTES", 10),
		},
		Harbor: HarborConfig{
			Enabled:            env.boolEnv("OPENLICENSD_HARBOR_ENABLED", false),
			URL:                os.Getenv("OPENLICENSD_HARBOR_URL"),
			AdminUsername:      os.Getenv("OPENLICENSD_HARBOR_ADMIN_USERNAME"),
			AdminPassword:      os.Getenv("OPENLICENSD_HARBOR_ADMIN_PASSWORD"),
			Projects:           parseCSV(os.Getenv("OPENLICENSD_HARBOR_PROJECTS")),
			RobotDurationDays:  env.intEnv("OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS", 1),
			RobotNamePrefix:    getEnv("OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX", "openlicensd"),
			InsecureSkipVerify: env.boolEnv("OPENLICENSD_HARBOR_INSECURE_SKIP_VERIFY", false),
			Debug:              env.boolEnv("OPENLICENSD_HARBOR_DEBUG", false),
		},
		OIDC: OIDCConfig{
			Enabled:                         env.boolEnv("OPENLICENSD_OIDC_ENABLED", false),
			ProviderType:                    getEnv("OPENLICENSD_OIDC_PROVIDER_TYPE", "generic"),
			IdentityPolicy:                  getEnv("OPENLICENSD_OIDC_IDENTITY_POLICY", "verified_email"),
			EmailAuthority:                  os.Getenv("OPENLICENSD_OIDC_EMAIL_AUTHORITY"),
			TenantID:                        os.Getenv("OPENLICENSD_OIDC_TENANT_ID"),
			AdminSubjects:                   parseOIDCSelectors(os.Getenv("OPENLICENSD_OIDC_ADMIN_SUBJECTS"), false),
			AdminObjectIDs:                  parseOIDCSelectors(os.Getenv("OPENLICENSD_OIDC_ADMIN_OBJECT_IDS"), true),
			AutoProvision:                   env.boolEnv("OPENLICENSD_OIDC_AUTO_PROVISION", true),
			AutoLinkByEmail:                 env.boolEnv("OPENLICENSD_OIDC_AUTO_LINK_BY_EMAIL", false),
			RevokeSessionsOnProviderDisable: env.boolEnv("OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE", false),
			LegacyIssuer:                    os.Getenv("OPENLICENSD_OIDC_LEGACY_ISSUER"),
			IssuerURL:                       os.Getenv("OPENLICENSD_OIDC_ISSUER_URL"),
			ClientID:                        os.Getenv("OPENLICENSD_OIDC_CLIENT_ID"),
			ClientSecret:                    os.Getenv("OPENLICENSD_OIDC_CLIENT_SECRET"),
			RedirectURL:                     os.Getenv("OPENLICENSD_OIDC_REDIRECT_URL"),
			Scopes:                          parseOIDCScopes(os.Getenv("OPENLICENSD_OIDC_SCOPES")),
			DefaultRole:                     getEnv("OPENLICENSD_OIDC_DEFAULT_ROLE", "viewer"),
			ProviderName:                    getEnv("OPENLICENSD_OIDC_PROVIDER_NAME", "SSO"),
			AdminEmails:                     parseOIDCSelectors(os.Getenv("OPENLICENSD_OIDC_ADMIN_EMAILS"), true),
			RoleSync:                        getEnv("OPENLICENSD_OIDC_ROLE_SYNC", "on_create"),
			RoleMappingClaim:                os.Getenv("OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM"),
			AccessPolicyClaim:               os.Getenv("OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM"),
			AccessAllowedValues:             parseCSV(os.Getenv("OPENLICENSD_OIDC_ACCESS_ALLOWED_VALUES")),
		},
	}
	var roleMappingErr error
	cfg.OIDC.RoleMapping, roleMappingErr = parseRoleMapping(os.Getenv("OPENLICENSD_OIDC_ROLE_MAPPING"))
	if roleMappingErr != nil {
		return nil, fmt.Errorf("legacy OIDC role mapping: %w", roleMappingErr)
	}

	if err := cfg.OIDC.loadProviders(env); err != nil {
		return nil, err
	}
	if err := env.Err(); err != nil {
		return nil, err
	}

	if err := cfg.Database.validateConnection(); err != nil {
		return nil, err
	}
	cfg.DatabaseURL = cfg.Database.ConnectionString()
	if cfg.RequestTimeoutSeconds < 0 {
		return nil, fmt.Errorf("OPENLICENSD_REQUEST_TIMEOUT_SECONDS must be 0 or greater")
	}
	if cfg.RequestBodyMaxBytes < 1 {
		return nil, fmt.Errorf("OPENLICENSD_REQUEST_BODY_MAX_BYTES must be at least 1")
	}
	if cfg.SessionTTLHours < 1 {
		return nil, fmt.Errorf("OPENLICENSD_SESSION_TTL_HOURS must be at least 1")
	}
	if cfg.SessionMaxLifetimeHours < 1 || cfg.SessionMaxLifetimeHours > 87600 {
		return nil, fmt.Errorf("OPENLICENSD_SESSION_MAX_LIFETIME_HOURS must be between 1 and 87600")
	}
	if cfg.SessionCleanupIntervalMinutes < 0 {
		return nil, fmt.Errorf("OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES must be 0 or greater")
	}
	if cfg.AuditRetentionDays < 0 {
		return nil, fmt.Errorf("OPENLICENSD_AUDIT_RETENTION_DAYS must be 0 or greater")
	}
	if cfg.AuditCleanupIntervalMinutes < 0 {
		return nil, fmt.Errorf("OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES must be 0 or greater")
	}
	if cfg.AuditRetentionDays > 0 && cfg.AuditCleanupIntervalMinutes == 0 {
		return nil, fmt.Errorf("OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES must be greater than 0 when OPENLICENSD_AUDIT_RETENTION_DAYS is set")
	}
	if err := validateTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, err
	}
	if err := cfg.Log.validate(); err != nil {
		return nil, err
	}
	if err := cfg.Metrics.validate(cfg.Addr); err != nil {
		return nil, err
	}
	if err := cfg.Database.validate(); err != nil {
		return nil, err
	}
	if err := cfg.RateLimit.validate(); err != nil {
		return nil, err
	}

	if err := cfg.Harbor.validate(); err != nil {
		return nil, err
	}
	if cfg.OIDC.EmailAuthority == "" {
		cfg.OIDC.EmailAuthority = "none"
		if cfg.OIDC.IssuerURL == "https://accounts.google.com" {
			cfg.OIDC.EmailAuthority = "google"
		}
	}
	if err := cfg.OIDC.validateProviders(); err != nil {
		return nil, err
	}
	if !cfg.LocalLoginEnabled && (!cfg.OIDC.Enabled || len(cfg.OIDC.EffectiveProviders()) == 0) {
		return nil, fmt.Errorf("at least one login method must be enabled: set OPENLICENSD_LOCAL_LOGIN_ENABLED or OPENLICENSD_OIDC_ENABLED")
	}

	return cfg, nil
}

func (c *Config) SessionCleanupInterval() time.Duration {
	return time.Duration(c.SessionCleanupIntervalMinutes) * time.Minute
}

func (c *Config) AuditRetention() time.Duration {
	return time.Duration(c.AuditRetentionDays) * 24 * time.Hour
}

func (c *Config) AuditCleanupInterval() time.Duration {
	return time.Duration(c.AuditCleanupIntervalMinutes) * time.Minute
}

func (c *Config) AuditRetentionEnabled() bool {
	return c.AuditRetentionDays > 0 && c.AuditCleanupIntervalMinutes > 0
}

func (c *Config) RequestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutSeconds) * time.Second
}

func (c *Config) ReadTimeout() time.Duration {
	const readHeaderTimeout = 10 * time.Second
	if d := c.RequestTimeout(); d > 0 {
		return d + readHeaderTimeout
	}
	return 60 * time.Second
}

func (o OIDCConfig) IsAdminEmail(email string) bool {
	normalized := strings.ToLower(strings.TrimSpace(email))
	for _, admin := range o.AdminEmails {
		if admin == normalized {
			return true
		}
	}
	return false
}

func (d DatabaseConfig) validate() error {
	if err := d.validateConnection(); err != nil {
		return err
	}
	if d.MaxConns < 0 {
		return fmt.Errorf("OPENLICENSD_DATABASE_MAX_CONNS must be 0 or greater")
	}
	if d.MinConns < 0 {
		return fmt.Errorf("OPENLICENSD_DATABASE_MIN_CONNS must be 0 or greater")
	}
	if d.MaxConnIdleMinutes < 0 {
		return fmt.Errorf("OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES must be 0 or greater")
	}
	if d.StatementTimeoutSeconds < 0 {
		return fmt.Errorf("OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS must be 0 or greater")
	}
	if d.MaxConns > 0 && d.MinConns > d.MaxConns {
		return fmt.Errorf("OPENLICENSD_DATABASE_MIN_CONNS must not exceed OPENLICENSD_DATABASE_MAX_CONNS")
	}
	return nil
}

func (m MetricsConfig) validate(apiAddr string) error {
	if !m.Enabled {
		return nil
	}
	if strings.TrimSpace(m.Addr) == "" {
		return fmt.Errorf("OPENLICENSD_METRICS_ADDR must not be empty when OPENLICENSD_METRICS_ENABLED is true")
	}
	if m.Addr == apiAddr {
		return fmt.Errorf("OPENLICENSD_METRICS_ADDR must differ from OPENLICENSD_ADDR")
	}
	return nil
}

func (l LogConfig) validate() error {
	switch strings.ToLower(l.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("OPENLICENSD_LOG_LEVEL must be debug, info, warn, or error")
	}
	switch strings.ToLower(l.Format) {
	case "json", "text":
	default:
		return fmt.Errorf("OPENLICENSD_LOG_FORMAT must be json or text")
	}
	return nil
}

func (r RateLimitConfig) validate() error {
	switch r.Backend {
	case "memory", "postgres":
	default:
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_BACKEND must be memory or postgres")
	}
	if !r.Enabled {
		return nil
	}
	if r.PublicPerMinute < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE must be at least 1")
	}
	if r.PublicBurst < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_PUBLIC_BURST must be at least 1")
	}
	if r.LoginPerMinute < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE must be at least 1")
	}
	if r.LoginBurst < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_LOGIN_BURST must be at least 1")
	}
	if r.AuthenticatedPerMinute < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE must be at least 1")
	}
	if r.AuthenticatedBurst < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST must be at least 1")
	}
	if r.IdleMinutes < 1 {
		return fmt.Errorf("OPENLICENSD_RATE_LIMIT_IDLE_MINUTES must be at least 1")
	}
	return nil
}

func validateTrustedProxies(entries []string) error {
	for _, entry := range entries {
		if strings.Contains(entry, "/") {
			if _, err := netip.ParsePrefix(entry); err != nil {
				return fmt.Errorf("invalid OPENLICENSD_TRUSTED_PROXIES entry %q: %w", entry, err)
			}
			continue
		}
		if _, err := netip.ParseAddr(entry); err != nil {
			return fmt.Errorf("invalid OPENLICENSD_TRUSTED_PROXIES entry %q: %w", entry, err)
		}
	}
	return nil
}

func (h HarborConfig) validate() error {
	if !h.Enabled {
		return nil
	}

	if h.URL == "" {
		return fmt.Errorf("OPENLICENSD_HARBOR_URL is required when OPENLICENSD_HARBOR_ENABLED is true")
	}
	if h.AdminUsername == "" {
		return fmt.Errorf("OPENLICENSD_HARBOR_ADMIN_USERNAME is required when OPENLICENSD_HARBOR_ENABLED is true")
	}
	if h.AdminPassword == "" {
		return fmt.Errorf("OPENLICENSD_HARBOR_ADMIN_PASSWORD is required when OPENLICENSD_HARBOR_ENABLED is true")
	}
	if len(h.Projects) == 0 {
		return fmt.Errorf("OPENLICENSD_HARBOR_PROJECTS is required when OPENLICENSD_HARBOR_ENABLED is true")
	}
	if h.RobotDurationDays < 1 {
		return fmt.Errorf("OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS must be at least 1")
	}
	if h.RobotNamePrefix == "" {
		return fmt.Errorf("OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX must not be empty")
	}

	return nil
}

func (o OIDCConfig) validate() error {
	if !o.Enabled {
		return nil
	}
	if err := o.validateAuthorization(); err != nil {
		return err
	}

	if o.ProviderType != "generic" && o.ProviderType != "google" && o.ProviderType != "entra" {
		return fmt.Errorf("invalid OIDC provider type")
	}
	if o.IdentityPolicy != "verified_email" && o.IdentityPolicy != "trusted_issuer" {
		return fmt.Errorf("invalid OIDC identity policy")
	}
	if o.EmailAuthority != "none" && o.EmailAuthority != "google" && o.EmailAuthority != "provider_verified" {
		return fmt.Errorf("invalid OIDC email authority")
	}
	if o.IdentityPolicy == "trusted_issuer" && (o.ProviderType != "entra" || o.DefaultRole == "admin") {
		return fmt.Errorf("trusted_issuer requires Entra and a non-admin default role")
	}
	if o.EmailAuthority == "google" && o.IssuerURL != "https://accounts.google.com" {
		return fmt.Errorf("google email authority requires Google issuer")
	}
	if o.IssuerURL == "https://accounts.google.com" && o.EmailAuthority == "provider_verified" {
		return fmt.Errorf("google issuer cannot use provider_verified email authority; use google authority")
	}
	if o.ProviderType == "google" && o.IssuerURL != "https://accounts.google.com" {
		return fmt.Errorf("google provider requires Google issuer")
	}
	if o.ProviderType == "google" && (o.IdentityPolicy != "verified_email" || (o.EmailAuthority != "google" && o.EmailAuthority != "none")) {
		return fmt.Errorf("google provider requires verified_email identity policy and google or none email authority")
	}
	if o.ProviderType != "entra" && isMicrosoftIssuer(o.IssuerURL) {
		return fmt.Errorf("microsoft Entra issuer requires the entra provider type and tenant validation")
	}
	if o.ProviderType == "entra" {
		tenant, err := uuid.Parse(o.TenantID)
		if err != nil || tenant == uuid.Nil || tenant.String() != o.TenantID || o.TenantID == "9188040d-6c67-4c5b-b112-36a304b66dad" || o.IssuerURL != "https://login.microsoftonline.com/"+o.TenantID+"/v2.0" {
			return fmt.Errorf("entra requires a tenant-specific issuer and valid tenant ID")
		}
		if o.EmailAuthority != "none" || len(o.AdminEmails) > 0 {
			return fmt.Errorf("entra cannot use email authority or admin email selectors")
		}
	}
	for _, id := range o.AdminObjectIDs {
		parsed, err := uuid.Parse(id)
		if o.ProviderType != "entra" || err != nil || parsed == uuid.Nil || parsed.String() != id {
			return fmt.Errorf("invalid Entra administrator object ID")
		}
	}
	if o.AutoLinkByEmail && o.EmailAuthority == "none" {
		return fmt.Errorf("automatic email linking requires email authority")
	}
	if len(o.AdminEmails) > 0 && o.EmailAuthority == "none" {
		return fmt.Errorf("OIDC administrator email selectors require an authoritative email policy; configure email authority or use administrator subjects")
	}
	if err := o.validateSelectors(); err != nil {
		return err
	}
	if o.IssuerURL == "" {
		return fmt.Errorf("OPENLICENSD_OIDC_ISSUER_URL is required when OPENLICENSD_OIDC_ENABLED is true")
	}
	if o.ClientID == "" {
		return fmt.Errorf("OPENLICENSD_OIDC_CLIENT_ID is required when OPENLICENSD_OIDC_ENABLED is true")
	}
	if o.ClientSecret == "" {
		return fmt.Errorf("OPENLICENSD_OIDC_CLIENT_SECRET is required when OPENLICENSD_OIDC_ENABLED is true")
	}
	if o.RedirectURL == "" {
		return fmt.Errorf("OPENLICENSD_OIDC_REDIRECT_URL is required when OPENLICENSD_OIDC_ENABLED is true")
	}
	if !isValidRole(o.DefaultRole) {
		return fmt.Errorf("OPENLICENSD_OIDC_DEFAULT_ROLE must be admin, operator, or viewer")
	}
	if o.ProviderName == "" {
		return fmt.Errorf("OPENLICENSD_OIDC_PROVIDER_NAME must not be empty")
	}
	if err := o.validateURLsAndScopes(); err != nil {
		return err
	}

	return nil
}

func isValidRole(role string) bool {
	switch role {
	case "admin", "operator", "viewer":
		return true
	default:
		return false
	}
}

func parseOIDCScopes(value string) []string {
	if value == "" {
		return []string{"openid", "profile", "email"}
	}
	return parseOIDCSelectors(value, false)
}

func parseOIDCSelectors(value string, lower bool) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
		if lower {
			parts[i] = strings.ToLower(parts[i])
		}
	}
	return parts
}

type envReader struct {
	err error
}

func newEnvReader() *envReader {
	return &envReader{}
}

func (r *envReader) Err() error {
	return r.err
}

func (r *envReader) boolEnv(key string, fallback bool) bool {
	if r.err != nil {
		return fallback
	}
	parsed, err := parseBoolEnv(key, fallback)
	if err != nil {
		r.err = err
		return fallback
	}
	return parsed
}

func (r *envReader) intEnv(key string, fallback int) int {
	if r.err != nil {
		return fallback
	}
	parsed, err := parseIntEnv(key, fallback)
	if err != nil {
		r.err = err
		return fallback
	}
	return parsed
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseBoolEnv(key string, fallback bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a boolean (true/false/1/0), got %q", key, v)
	}
	return parsed, nil
}

func parseIntEnv(key string, fallback int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return fallback, fmt.Errorf("%s must be an integer, got %q", key, v)
	}
	return parsed, nil
}

func parseCSV(value string) []string {
	if value == "" {
		return nil
	}

	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
