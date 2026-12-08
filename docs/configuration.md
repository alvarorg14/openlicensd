# Configuration

OpenLicensd is configured entirely through environment variables. In Kubernetes, these are set via the Helm chart's `config`, `secret`, and `extraEnv` values.

Unset or empty variables use the documented default. Boolean variables accept `true`, `false`, `1`, or `0` (case-insensitive). Integer variables accept base-10 integers. Invalid boolean or integer values fail startup with `config load failed` instead of silently falling back to the default.

## Environment variables

### Core

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_ADDR` | `:8080` | No | HTTP listen address |
| `OPENLICENSD_DATABASE_HOST` | — | **Yes** | PostgreSQL host |
| `OPENLICENSD_DATABASE_PORT` | `5432` | No | PostgreSQL port |
| `OPENLICENSD_DATABASE_USER` | — | **Yes** | PostgreSQL user |
| `OPENLICENSD_DATABASE_PASSWORD` | — | No | PostgreSQL password |
| `OPENLICENSD_DATABASE_NAME` | — | **Yes** | PostgreSQL database name |
| `OPENLICENSD_DATABASE_SSLMODE` | `require` | No | PostgreSQL `sslmode` |
| `OPENLICENSD_DATABASE_OPTIONS` | — | No | Optional libpq keyword/value pairs (for example `connect_timeout=5 application_name=openlicensd`) |
| `OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL` | — | Yes on empty DB | Email for the first admin user |
| `OPENLICENSD_BOOTSTRAP_ADMIN_NAME` | `Administrator` | No | Display name for bootstrap admin |
| `OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH` | — | Yes on empty DB | Bcrypt hash for bootstrap admin password |
| `OPENLICENSD_SESSION_TTL_HOURS` | `24` | No | Session inactivity lifetime in hours |
| `OPENLICENSD_SESSION_MAX_LIFETIME_HOURS` | `168` | No | Absolute lifetime for newly created sessions in hours (1–87600) |
| `OPENLICENSD_REQUEST_TIMEOUT_SECONDS` | `30` | No | Per-request context deadline in seconds; `0` disables |
| `OPENLICENSD_REQUEST_BODY_MAX_BYTES` | `1048576` | No | Maximum HTTP request body size in bytes |
| `OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES` | `60` | No | Interval for deleting expired/revoked sessions (`0` disables) |
| `OPENLICENSD_AUDIT_RETENTION_DAYS` | `0` | No | Delete audit events older than this many days (`0` disables; requires cleanup interval > 0) |
| `OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES` | `1440` | No | Interval for audit retention pruning when retention days > 0 (`0` disables the background job) |
| `OPENLICENSD_COOKIE_SECURE` | `true` | No | Set `Secure` flag on session cookies; when `true`, also enables `Strict-Transport-Security` response headers |
| `OPENLICENSD_LOCAL_LOGIN_ENABLED` | `true` | No | Allow email/password login |

### Logging

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_LOG_LEVEL` | `info` | No | Log level: `debug`, `info`, `warn`, or `error` |
| `OPENLICENSD_LOG_FORMAT` | `json` | No | Log output format: `json` or `text` |

Logs are written to stderr. Each HTTP request emits a completion line with `request_id`, `method`, `path`, `status`, `bytes`, `duration_ms`, and `remote_addr`. Handler and integration logs reuse the same `request_id` for correlation.

Example JSON line:

```json
{"time":"2026-08-31T12:00:00.000Z","level":"INFO","msg":"request completed","request_id":"abc-123","method":"POST","path":"/api/v1/validate","status":200,"bytes":84,"duration_ms":12,"remote_addr":"127.0.0.1:12345"}
```

Common structured attributes: `request_id`, `client_ip`, `user_id`, `email`, `license_key_prefix`, `product_code`, `reason`, `err`.

| Level | Examples |
|-------|----------|
| `error` | Internal handler failures (`writeInternalError`), Harbor robot creation failures |
| `warn` | Failed logins, OIDC callback failures, rate-limit denials, best-effort store write failures |
| `info` | Request completion, successful logins, license validation outcomes, migrations, startup/shutdown |
| `debug` | Harbor API traffic when `OPENLICENSD_HARBOR_DEBUG=true` |

Login success and failure records include `email` and `client_ip`. Plan log retention in your aggregator accordingly — license keys are never logged (only `license_key_prefix`).

Set `OPENLICENSD_LOG_FORMAT=text` for human-readable local development output.

### Metrics

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_METRICS_ENABLED` | `true` | No | Enable Prometheus `/metrics` on a dedicated listener |
| `OPENLICENSD_METRICS_ADDR` | `:9090` | No | Metrics listen address (must differ from `OPENLICENSD_ADDR`) |

See [metrics.md](metrics.md) for the full metric catalog and scrape configuration.

### Database pool

Connection settings above are assembled into a libpq keyword/value string internally. Pool tuning env vars apply after the connection is established.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_DATABASE_MAX_CONNS` | `0` | No | Maximum pool connections; `0` uses pgx default (`max(4, NumCPU)`) |
| `OPENLICENSD_DATABASE_MIN_CONNS` | `0` | No | Minimum pool connections; `0` uses pgx default |
| `OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES` | `0` | No | Close idle connections after this many minutes; `0` uses pgx default (`30m`) |
| `OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS` | `0` | No | PostgreSQL `statement_timeout` in seconds; `0` leaves the server default |

Non-zero pool env vars override pgx defaults. Effective pool limits appear in the `openlicensd_db_pool_*` Prometheus gauges — see [metrics.md](metrics.md).

### Rate limiting

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_TRUSTED_PROXIES` | — | No | Comma-separated trusted proxy IPs or CIDRs. When the direct peer matches, `X-Forwarded-For` is used to resolve the client IP |
| `OPENLICENSD_RATE_LIMIT_ENABLED` | `true` | No | Enable rate limiting on public, login, and authenticated endpoints |
| `OPENLICENSD_RATE_LIMIT_BACKEND` | `memory` | No | Backend: `memory` (per-replica buckets) or `postgres` (shared buckets across replicas) |
| `OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE` | `600` | No | Sustained request rate for `/validate` and `/registry-credentials` |
| `OPENLICENSD_RATE_LIMIT_PUBLIC_BURST` | `60` | No | Burst capacity for public endpoints |
| `OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE` | `30` | No | Sustained request rate for `/auth/login` and OIDC login/callback |
| `OPENLICENSD_RATE_LIMIT_LOGIN_BURST` | `10` | No | Burst capacity for login endpoints |
| `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE` | `300` | No | Sustained request rate for authenticated admin endpoints (per user or API token) |
| `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST` | `60` | No | Burst capacity for authenticated admin endpoints |
| `OPENLICENSD_RATE_LIMIT_IDLE_MINUTES` | `10` | No | Minutes before an unused bucket is evicted (`memory`: from process memory; `postgres`: from the database) |
| `OPENLICENSD_RATE_LIMIT_FAIL_OPEN` | `true` | No | When backend is `postgres`, allow requests on bucket store errors (`true`, default) or deny with `429` (`false`) |

With the default `memory` backend, limits are per process — effective throughput scales with replica count. Set `OPENLICENSD_RATE_LIMIT_BACKEND=postgres` when running multiple replicas so all pods share one global budget per scope and bucket key; this adds a database write on each rate-limited request. With the default `OPENLICENSD_RATE_LIMIT_FAIL_OPEN=true`, postgres backend errors allow the request (fail-open); set `false` to deny with `429` instead. This fail-open default is frozen for 1.x — see [COMPATIBILITY.md](../COMPATIBILITY.md). Monitor `openlicensd_rate_limit_errors_total` in [metrics.md](metrics.md). Public and login scopes key buckets by client IP; the authenticated scope keys buckets by user ID or API token ID after authentication. Set `OPENLICENSD_TRUSTED_PROXIES` when running behind an ingress or load balancer. See [scaling.md](scaling.md) for HA guidance and recommended replica counts.

### OIDC SSO (optional)

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE` | `false` | No | Revoke OIDC sessions for issuers no longer configured |
| `OPENLICENSD_OIDC_ENABLED` | `false` | No | Enable OIDC SSO |
| `OPENLICENSD_OIDC_PROVIDERS` | — | No | Comma-separated named provider IDs; cannot be combined with legacy provider settings |
| `OPENLICENSD_OIDC_LEGACY_ISSUER` | — | No | One-time confirmed historical issuer for identity migration |
| `OPENLICENSD_OIDC_PROVIDER_TYPE` | `generic` | No | `generic`, `google`, or `entra` |
| `OPENLICENSD_OIDC_IDENTITY_POLICY` | `verified_email` | No | `verified_email` or Entra-only `trusted_issuer` |
| `OPENLICENSD_OIDC_EMAIL_AUTHORITY` | `none` | No | `none`, `google`, or `provider_verified`; Google issuer infers Google authority when unset |
| `OPENLICENSD_OIDC_TENANT_ID` | — | Entra | Tenant UUID |
| `OPENLICENSD_OIDC_AUTO_PROVISION` | `true` | No | Create users for new identities |
| `OPENLICENSD_OIDC_ROLE_SYNC` | `on_create` | No | Apply role mappings only when creating users |
| `OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM` | — | No | `roles` or `groups` ID-token claim |
| `OPENLICENSD_OIDC_ROLE_MAPPING` | — | No | JSON object mapping claim values to `admin`, `operator`, or `viewer` |
| `OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM` | — | No | Optional `roles` or `groups` sign-in allowlist claim |
| `OPENLICENSD_OIDC_ACCESS_ALLOWED_VALUES` | — | No | Comma-separated accepted values for that claim |
| `OPENLICENSD_OIDC_AUTO_LINK_BY_EMAIL` | `false` | No | Link eligible local accounts using authoritative verified email |
| `OPENLICENSD_OIDC_ADMIN_SUBJECTS` | — | No | Case-sensitive administrator subject selectors |
| `OPENLICENSD_OIDC_ADMIN_OBJECT_IDS` | — | No | Entra administrator Object IDs |
| `OPENLICENSD_OIDC_ISSUER_URL` | — | Yes when enabled | OIDC issuer URL |
| `OPENLICENSD_OIDC_CLIENT_ID` | — | Yes when enabled | OAuth client ID |
| `OPENLICENSD_OIDC_CLIENT_SECRET` | — | Yes when enabled | OAuth client secret |
| `OPENLICENSD_OIDC_REDIRECT_URL` | — | Yes when enabled | Callback URL registered with the IdP |
| `OPENLICENSD_OIDC_SCOPES` | `openid,profile,email` | No | Comma-separated scopes |
| `OPENLICENSD_OIDC_DEFAULT_ROLE` | `viewer` | No | Role for newly provisioned SSO users |
| `OPENLICENSD_OIDC_PROVIDER_NAME` | `SSO` | No | SSO button label on the login page |
| `OPENLICENSD_OIDC_ADMIN_EMAILS` | — | No | Authoritative verified emails that receive `admin` on first SSO login |

See [oidc-sso.md](oidc-sso.md) for provider setup walkthroughs and troubleshooting.

### Harbor (optional)

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OPENLICENSD_HARBOR_ENABLED` | `false` | No | Enable Harbor registry credentials endpoint |
| `OPENLICENSD_HARBOR_URL` | — | Yes when enabled | Harbor base URL |
| `OPENLICENSD_HARBOR_ADMIN_USERNAME` | — | Yes when enabled | Harbor admin username for robot creation |
| `OPENLICENSD_HARBOR_ADMIN_PASSWORD` | — | Yes when enabled | Harbor admin password for robot creation |
| `OPENLICENSD_HARBOR_PROJECTS` | — | Yes when enabled | Comma-separated Harbor project namespaces |
| `OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS` | `1` | No | Robot account lifetime in days (minimum `1`) |
| `OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX` | `openlicensd` | No | Prefix for generated robot account names |
| `OPENLICENSD_HARBOR_INSECURE_SKIP_VERIFY` | `false` | No | Skip TLS verification for Harbor |
| `OPENLICENSD_HARBOR_DEBUG` | `false` | No | Log Harbor API requests/responses; include error details in `502` responses |

See [harbor-registry-credentials.md](harbor-registry-credentials.md) for Harbor setup details.

## Generating secrets

### Bootstrap admin password hash

```bash
make hash-password PASSWORD=your-secure-password
```

Set the output as `OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH`. For SSO-only bootstrap, URL and scope validation, and offline administrator recovery, see [OIDC administrator bootstrap and recovery](oidc-sso.md#administrator-bootstrap-and-recovery).

### Local development

```bash
cp .env.example .env
# Edit .env — set OPENLICENSD_COOKIE_SECURE=false for HTTP dev
make dev-db-reset   # required after schema changes
make dev-server
```

The defaults use a local PostgreSQL instance started by `make dev-db`.

## Helm values mapping

### `config` → environment variables

| Helm value | Environment variable |
|------------|---------------------|
| `config.addr` | `OPENLICENSD_ADDR` |
| `config.sessionTTLHours` | `OPENLICENSD_SESSION_TTL_HOURS` |
| `config.sessionMaxLifetimeHours` | `OPENLICENSD_SESSION_MAX_LIFETIME_HOURS` |
| `config.oidc.sessionPolicy.revokeOnProviderDisable` | `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE` |
| `config.requestTimeoutSeconds` | `OPENLICENSD_REQUEST_TIMEOUT_SECONDS` |
| `config.requestBodyMaxBytes` | `OPENLICENSD_REQUEST_BODY_MAX_BYTES` |
| `config.sessionCleanupIntervalMinutes` | `OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES` |
| `config.auditRetentionDays` | `OPENLICENSD_AUDIT_RETENTION_DAYS` |
| `config.auditCleanupIntervalMinutes` | `OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES` |
| `config.cookieSecure` | `OPENLICENSD_COOKIE_SECURE` |
| `config.localLoginEnabled` | `OPENLICENSD_LOCAL_LOGIN_ENABLED` |
| `config.log.format` | `OPENLICENSD_LOG_FORMAT` |
| `config.log.level` | `OPENLICENSD_LOG_LEVEL` |
| `config.metrics.addr` | `OPENLICENSD_METRICS_ADDR` |
| `config.metrics.enabled` | `OPENLICENSD_METRICS_ENABLED` |
| `config.database.host` | `OPENLICENSD_DATABASE_HOST` |
| `config.database.port` | `OPENLICENSD_DATABASE_PORT` |
| `config.database.user` | `OPENLICENSD_DATABASE_USER` |
| `config.database.name` | `OPENLICENSD_DATABASE_NAME` |
| `config.database.sslmode` | `OPENLICENSD_DATABASE_SSLMODE` |
| `config.database.options` | `OPENLICENSD_DATABASE_OPTIONS` |
| `config.database.maxConns` | `OPENLICENSD_DATABASE_MAX_CONNS` |
| `config.database.minConns` | `OPENLICENSD_DATABASE_MIN_CONNS` |
| `config.database.maxConnIdleMinutes` | `OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES` |
| `config.database.statementTimeoutSeconds` | `OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS` |
| `config.bootstrapAdmin.email` | `OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL` |
| `config.bootstrapAdmin.name` | `OPENLICENSD_BOOTSTRAP_ADMIN_NAME` |
| `config.trustedProxies` | `OPENLICENSD_TRUSTED_PROXIES` |
| `config.rateLimit.enabled` | `OPENLICENSD_RATE_LIMIT_ENABLED` |
| `config.rateLimit.backend` | `OPENLICENSD_RATE_LIMIT_BACKEND` |
| `config.rateLimit.publicPerMinute` | `OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE` |
| `config.rateLimit.publicBurst` | `OPENLICENSD_RATE_LIMIT_PUBLIC_BURST` |
| `config.rateLimit.loginPerMinute` | `OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE` |
| `config.rateLimit.loginBurst` | `OPENLICENSD_RATE_LIMIT_LOGIN_BURST` |
| `config.rateLimit.authenticatedPerMinute` | `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE` |
| `config.rateLimit.authenticatedBurst` | `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST` |
| `config.rateLimit.idleMinutes` | `OPENLICENSD_RATE_LIMIT_IDLE_MINUTES` |
| `config.rateLimit.failOpen` | `OPENLICENSD_RATE_LIMIT_FAIL_OPEN` |
| `config.oidc.enabled` | `OPENLICENSD_OIDC_ENABLED` |
| `config.oidc.issuerUrl` | `OPENLICENSD_OIDC_ISSUER_URL` |
| `config.oidc.clientId` | `OPENLICENSD_OIDC_CLIENT_ID` |
| `config.oidc.redirectUrl` | `OPENLICENSD_OIDC_REDIRECT_URL` |
| `config.oidc.scopes` | `OPENLICENSD_OIDC_SCOPES` |
| `config.oidc.defaultRole` | `OPENLICENSD_OIDC_DEFAULT_ROLE` |
| `config.oidc.roleSync` | `OPENLICENSD_OIDC_ROLE_SYNC` |
| `config.oidc.roleMapping.claim` | `OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM` |
| `config.oidc.roleMapping.mappings` | `OPENLICENSD_OIDC_ROLE_MAPPING` |
| `config.oidc.accessPolicy.claim` | `OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM` |
| `config.oidc.accessPolicy.allowedValues` | `OPENLICENSD_OIDC_ACCESS_ALLOWED_VALUES` |
| `config.oidc.providerName` | `OPENLICENSD_OIDC_PROVIDER_NAME` |
| `config.oidc.providerType` | `OPENLICENSD_OIDC_PROVIDER_TYPE` |
| `config.oidc.identityPolicy` | `OPENLICENSD_OIDC_IDENTITY_POLICY` |
| `config.oidc.emailAuthority` | `OPENLICENSD_OIDC_EMAIL_AUTHORITY` |
| `config.oidc.tenantId` | `OPENLICENSD_OIDC_TENANT_ID` |
| `config.oidc.autoProvision` | `OPENLICENSD_OIDC_AUTO_PROVISION` |
| `config.oidc.autoLinkByEmail` | `OPENLICENSD_OIDC_AUTO_LINK_BY_EMAIL` |
| `config.oidc.adminSubjects` | `OPENLICENSD_OIDC_ADMIN_SUBJECTS` |
| `config.oidc.adminObjectIds` | `OPENLICENSD_OIDC_ADMIN_OBJECT_IDS` |
| `config.oidc.legacyIssuer` | `OPENLICENSD_OIDC_LEGACY_ISSUER` |
| `config.oidc.adminEmails` | `OPENLICENSD_OIDC_ADMIN_EMAILS` |
| `config.harbor.enabled` | `OPENLICENSD_HARBOR_ENABLED` |
| `config.harbor.url` | `OPENLICENSD_HARBOR_URL` |
| `config.harbor.projects` | `OPENLICENSD_HARBOR_PROJECTS` |
| `config.harbor.robotDurationDays` | `OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS` |
| `config.harbor.robotNamePrefix` | `OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX` |
| `config.harbor.insecureSkipVerify` | `OPENLICENSD_HARBOR_INSECURE_SKIP_VERIFY` |
| `config.harbor.debug` | `OPENLICENSD_HARBOR_DEBUG` |

### `secret.data` → environment variables

| Helm value | Environment variable |
|------------|---------------------|
| `secret.data.databasePassword` | `OPENLICENSD_DATABASE_PASSWORD` |
| `secret.data.bootstrapAdminPasswordHash` | `OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH` |
| `secret.data.oidcClientSecret` | `OPENLICENSD_OIDC_CLIENT_SECRET` |
| `secret.data.harborAdminUsername` | `OPENLICENSD_HARBOR_ADMIN_USERNAME` |
| `secret.data.harborAdminPassword` | `OPENLICENSD_HARBOR_ADMIN_PASSWORD` |

## Secret provisioning modes

### `create` (default)

Helm creates a Secret from `secret.data.*` values.

### `existing`

Set `secret.mode: existing` and `secret.existingSecret` to reference a pre-created Secret.

### `externalSecrets`

Set `secret.mode: externalSecrets` and configure `secret.externalSecrets.remoteRefs` to sync from an external secrets manager.

`OPENLICENSD_OIDC_LEGACY_ISSUER` is an optional, one-time confirmed historical issuer for migrating existing OIDC identities. See [OIDC SSO](./oidc-sso.md#upgrading-existing-oidc-identities) before upgrading.

For Compose authentication environment file precedence and named-provider settings, see [deployment](deployment.md#docker-compose-evaluation). For historical issuer and Secret migration, see the [upgrade runbook](upgrade.md#historical-oidc-identity-upgrade-migration-016).
