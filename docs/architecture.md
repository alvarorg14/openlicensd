# Architecture

## Overview

OpenLicensd is a single-binary license server with an embedded admin UI. It exposes a REST API for license management and public validation, backed by PostgreSQL. Published release binaries and container images target **Linux amd64 and arm64** (see [deployment.md](deployment.md#platforms)).

```mermaid
flowchart TB
  subgraph clients [Clients]
    adminUI[Admin UI]
    app[Client Application]
    docker[Docker CLI]
  end

  subgraph openlicensd [OpenLicensd]
    static[static handler]
    api[api server]
    auth[auth service]
    license[license package]
    store[store]
    harbor[harbor client]
  end

  subgraph external [External]
    pg[(PostgreSQL)]
    harborAPI[Harbor API]
  end

  adminUI -->|session cookie| api
  app -->|POST /validate| api
  docker -->|POST /registry-credentials| api
  adminUI --> static
  api --> auth
  api --> license
  api --> store
  api --> harbor
  store --> pg
  harbor --> harborAPI
```

## Components

| Package | Path | Responsibility |
|---------|------|----------------|
| `api` | `server/internal/api/` | HTTP router, handlers, request/response types |
| `auth` | `server/internal/auth/` | Bcrypt login, session cookies, CSRF, Bearer API tokens, role middleware |
| `oidc` | `server/internal/oidc/` | OIDC discovery, PKCE flow, ID token verification |
| `config` | `server/internal/config/` | Environment variable loading and validation |
| `harbor` | `server/internal/harbor/` | Harbor v2 REST client for ephemeral robot accounts |
| `license` | `server/internal/license/` | Key generation (Crockford Base32), SHA-256 hashing, validation logic |
| `logging` | `server/internal/logging/` | Structured `slog` output, request-scoped loggers, HTTP request logging middleware |
| `ratelimit` | `server/internal/ratelimit/` | Token bucket rate limiting for public, login, and authenticated endpoints (`memory` or `postgres` backend) |
| `maintenance` | `server/internal/maintenance/` | Background tasks (expired session cleanup, optional audit log retention pruning) |
| `store` | `server/internal/store/` | PostgreSQL CRUD, validation recording, migrations |
| `static` | `server/internal/static/` | Embedded Nuxt SPA file server with SPA fallback |

### Entry point

`server/cmd/openlicensd/main.go` loads configuration, connects to PostgreSQL, runs migrations, starts a background session cleanup task (when enabled), and starts the HTTP server with graceful shutdown.

Migrations are automatic, forward-only, and transactional. SQL files in `server/internal/store/migrations/` are embedded in the binary, applied once (recorded in `schema_migrations`), and serialized across concurrent startups with a PostgreSQL advisory lock. There is no down-migration path — rollback requires restoring a pre-upgrade database backup. See [upgrade.md](upgrade.md) for operator upgrade and rollback procedures.

For multi-replica deployments, sessions and OIDC state are shared via PostgreSQL and browser cookies — no session stickiness is required. Set `OPENLICENSD_RATE_LIMIT_BACKEND=postgres` when running more than one replica so rate limits are global. See [scaling.md](scaling.md).

### Admin UI

The UI is a Nuxt 4 SPA built from `ui/`:

```
ui/  →  npm run generate  →  server/internal/static/dist/  →  //go:embed
```

Git tracks a self-contained placeholder `index.html` so `go build` on a fresh clone serves a working page. Run `make ui` (or `make build`) locally, or rely on GoReleaser's pre-build hook, to embed the full Nuxt SPA.

In development, the UI runs on `:3000` and proxies `/api` to the Go server on `:8080`. In production, the built static files are embedded in the binary and served via the `NotFound` handler (SPA fallback to `200.html`). Lucide icons are bundled into the client at `nuxt generate` time (`@iconify-json/lucide` + `@nuxt/icon` client bundle) because the embedded UI's `Content-Security-Policy` does not allow runtime fetches to the Iconify API. All HTTP responses — including the embedded UI, API, and health probes — pass through security-header middleware that sets `Content-Security-Policy`, `X-Frame-Options`, and `X-Content-Type-Options`; `Strict-Transport-Security` is added when `OPENLICENSD_COOKIE_SECURE=true`. API request bodies are capped by `OPENLICENSD_REQUEST_BODY_MAX_BYTES` (default 1 MiB). API requests are bounded by configurable per-request context deadlines (`OPENLICENSD_REQUEST_TIMEOUT_SECONDS`, default 30 seconds); `/readyz` additionally caps database pings at 2 seconds.

The admin UI has a left sidebar with pages for **Licenses**, **Products**, **Policies**, **API Tokens**, **Audit Log**, and **Users** (admin only). Admins can reset user passwords from the Users page.

## Data model

```mermaid
erDiagram
    products ||--o{ policies : has
    products ||--o{ licenses : scopes
    policies ||--o{ licenses : governs
    licenses ||--o{ license_machines : tracks
```

### `products` table

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key |
| `name` | `TEXT` | Display name |
| `code` | `TEXT` | Unique machine identifier (sent by clients on validation) |
| `description` | `TEXT` | Optional description |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | Timestamps |

### `policies` table

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key |
| `product_id` | `UUID` | FK to `products` |
| `name` | `TEXT` | Policy name (unique per product) |
| `description` | `TEXT` | Optional description |
| `duration_days` | `INTEGER` | Null = perpetual; `CHECK (duration_days IS NULL OR duration_days >= 1)`; read **live** from the joined policy on validation (used to set `expires_at` on first validation when basis is `on_first_validation`) |
| `expiration_basis` | `TEXT` | `on_creation` or `on_first_validation`; read **live** while `expires_at` is still unset |
| `grace_period_days` | `INTEGER` | Days after expiry when validation still succeeds; `CHECK (grace_period_days >= 0)`; read **live** from the joined policy on every validation |
| `max_activations` | `INTEGER` | Policy default for new licenses; null = unlimited (`CHECK (max_activations IS NULL OR max_activations >= 1)`). Copied to `licenses.max_activations` at create and not backfilled on policy edit |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | Timestamps |

### `licenses` table

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key (auto-generated) |
| `label` | `TEXT` | Human-readable label |
| `key_hash` | `TEXT` | SHA-256 hash of the full license key (unique) |
| `key_prefix` | `TEXT` | First 5-character group (for display) |
| `product_id` | `UUID` | FK to `products` (required) |
| `policy_id` | `UUID` | FK to `policies` (required; composite FK ensures same product) |
| `expires_at` | `TIMESTAMPTZ` | **Snapshotted** expiration (derived from policy at create or first validation, or overridden at create/PATCH); not recalculated when the policy changes |
| `activated_at` | `TIMESTAMPTZ` | Set on first validation for `on_first_validation` policies |
| `revoked` | `BOOLEAN` | Whether the license is revoked |
| `created_at` | `TIMESTAMPTZ` | Creation timestamp |
| `last_validated_at` | `TIMESTAMPTZ` | Last successful validation lookup |
| `validation_count` | `BIGINT` | Successful validation count (`CHECK (validation_count >= 0)`) |
| `max_activations` | `INTEGER` | Snapshotted activation limit; null = unlimited with a **1000-machine ceiling** per license (`CHECK (max_activations IS NULL OR max_activations >= 1)`) |
| `metadata` | `JSONB` | Optional structured data for future entitlements; **schema-only** — not an HTTP field (see [COMPATIBILITY.md](../COMPATIBILITY.md#licensesmetadata-is-schema-only)) |

### `license_machines` table

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key |
| `license_id` | `UUID` | FK to `licenses` (cascade on delete) |
| `fingerprint` | `TEXT` | Client-supplied stable machine identifier (unique per license) |
| `name` | `TEXT` | Optional admin alias |
| `hostname` | `TEXT` | Optional client-supplied display hostname |
| `first_seen_at` | `TIMESTAMPTZ` | First activation time |
| `last_seen_at` | `TIMESTAMPTZ` | Last successful validation from this fingerprint |
| `last_seen_ip` | `TEXT` | Last client IP observed during validation |
| `validation_count` | `BIGINT` | Validations from this fingerprint (`CHECK (validation_count >= 0)`) |
| `deactivated_at` | `TIMESTAMPTZ` | Set when an operator releases the machine |
| `deactivated_by` | `UUID` | FK to `users`; operator who released the machine |

### `api_tokens` table

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key |
| `name` | `TEXT` | Unique display name (case-insensitive) |
| `token_hash` | `TEXT` | SHA-256 hash of the full bearer token (unique) |
| `token_prefix` | `TEXT` | Display prefix (`olsd_` + first 8 hex chars) |
| `role` | `TEXT` | `admin`, `operator`, or `viewer` |
| `created_by` | `UUID` | Nullable FK to `users` (audit reference; `ON DELETE SET NULL`) |
| `last_used_at` | `TIMESTAMPTZ` | Last authenticated request (throttled writes) |
| `expires_at` | `TIMESTAMPTZ` | Optional expiration |
| `revoked_at` | `TIMESTAMPTZ` | Set on revocation (soft revoke; row retained in lists) |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | Timestamps |

Only the SHA-256 hash of the API token is stored.

### `audit_events` table

Append-only audit trail of successful admin mutations. Database triggers reject updates and allow deletions only when the server sets the prune flag inside a retention transaction. Audit events retain their actor IDs when a user or API token is deleted.

| Column | Type | Description |
|--------|------|-------------|
| `id` | `UUID` | Primary key |
| `occurred_at` | `TIMESTAMPTZ` | When the action completed |
| `action` | `TEXT` | Action identifier (e.g. `product.create`, `license.revoke`) |
| `resource_type` | `TEXT` | Target resource type |
| `resource_id` | `UUID` | Nullable FK to the affected resource |
| `resource_label` | `TEXT` | Human-readable resource name at time of action |
| `actor_user_id` | `UUID` | Nullable snapshot of the user ID at the time of the action |
| `actor_token_id` | `UUID` | Nullable snapshot of the API token ID at the time of the action |
| `actor_name` | `TEXT` | Denormalized actor display name |
| `actor_email` | `TEXT` | Denormalized actor email (session auth only) |
| `actor_role` | `TEXT` | Role at time of action |
| `auth_method` | `TEXT` | `session` or `api_token` |
| `client_ip` | `TEXT` | Resolved client IP |
| `user_agent` | `TEXT` | HTTP User-Agent header |
| `request_id` | `TEXT` | Correlation ID from request logging |
| `request_method` | `TEXT` | HTTP method |
| `request_path` | `TEXT` | Request path |
| `response_status` | `INTEGER` | HTTP status code |
| `metadata` | `JSONB` | Optional structured details |

Retention is operator-configured, not API-driven. When `OPENLICENSD_AUDIT_RETENTION_DAYS` is greater than zero, a background pruner deletes rows older than the retention window using a transaction-scoped session flag that satisfies the delete trigger. Without retention enabled, the table grows until an operator exports or archives data externally. A database superuser can still bypass triggers; restrict DBA access for compliance use cases.

### Expiry semantics

Policy fields are a mix of **snapshotted** license columns and **live** values read from the joined `policies` row on every license load (including validation). Editing a policy can therefore change validation outcomes for existing licenses.

| Field | Behavior | Policy edit affects existing licenses? |
|-------|----------|----------------------------------------|
| `licenses.max_activations` | **Snapshotted** at create from the policy default (or create override) | No — only `PATCH /licenses/{id}` changes it |
| `licenses.expires_at` | **Snapshotted** once written (at create for `on_creation`, or on first validation for `on_first_validation`) | No — already-set expiry is not recalculated |
| `policies.grace_period_days` | **Live** — joined on every validation | Yes — grace window and `expired` vs `in_grace_period` change immediately |
| `policies.duration_days` | **Live** only while `expires_at` is still unset (`on_first_validation` pending) | Only for licenses not yet activated |
| `policies.expiration_basis` | **Live** only while `expires_at` is still unset | Only for licenses not yet activated |
| `policies.name` | **Live** — joined for list/validate responses (`policy` / `policy_name`) | Yes — display name only |

- `on_creation`: `expires_at` is set when the license is created from the policy's `duration_days`.
- `on_first_validation`: `expires_at` and `activated_at` are set on the first validation using the **current** policy `duration_days`.
- `grace_period_days` allows validation to succeed briefly after `expires_at` (response includes `in_grace_period: true`); the grace window comes from the **current** policy value.

## License key format

New keys are generated in a human-readable grouped format using Crockford Base32:

```
XXXXX-XXXXX-XXXXX-XXXXX-XXXXX
```

Example: `X4F9K-7QP2M-3RH8N-BW6TG-YZ2CD`

- 5 groups of 5 characters, separated by dashes
- Charset: `0-9`, `A-Z` excluding ambiguous characters (`I`, `L`, `O`, `U`)
- ~125 bits of entropy
- Only the first group is stored as `key_prefix` for display
- Validation normalizes input before hashing: uppercase, optional dashes, and Crockford `I`/`L`→`1`, `O`→`0` mapping

## Request flows

### License validation

```mermaid
sequenceDiagram
  participant Client
  participant API
  participant License
  participant Store
  participant PG as PostgreSQL

  Client->>API: POST /api/v1/validate {key, product?, fingerprint?, hostname?}
  API->>License: NormalizeKey(key) then HashKey
  API->>Store: GetLicenseByKeyHash(hash)
  Store->>PG: SELECT with product/policy join
  PG-->>Store: license row
  Store-->>API: license
  opt on_first_validation and not yet activated
    API->>Store: ActivateLicense(id, expires_at)
  end
  API->>License: Validate(expires_at, grace, product)
  opt valid and max_activations set
    API->>Store: RecordActivation(license_id, fingerprint)
  end
  opt result.Valid
    API->>Store: RecordValidation(id)
  end
  API-->>Client: 200 {valid, product, policy, reason?, activation_count?, max_activations?}
```

Validation always returns HTTP 200 with a `ValidationResult` envelope (`valid` + optional `reason`). This dual envelope is frozen before v1.0: `/registry-credentials` returns HTTP 403 with `{ "error": "<reason>" }` for the same rejection codes. When validation succeeds (`valid: true`), `last_validated_at` and `validation_count` are updated. Failed lookups (not found, revoked, expired, product mismatch, fingerprint required, activation limit) do not increment usage. Activation limits count **distinct machine fingerprints**, not validation events. When a license has `max_activations`, clients must send a `fingerprint` or receive `fingerprint_required`. New fingerprints beyond the limit receive `activation_limit`.

### Harbor registry credentials

```mermaid
sequenceDiagram
  participant Client
  participant API
  participant Store
  participant Harbor

  Client->>API: POST /api/v1/registry-credentials {key}
  API->>Store: resolveValidLicense(key)
  alt invalid license
    API-->>Client: 403 {error: reason}
  else valid license
    API->>Harbor: CreateEphemeralRobot(projects, duration, prefix, keyPrefix)
    Harbor-->>API: {name, secret, expires_at}
    API->>Harbor: CleanupExpiredRobots(prefix)
    API-->>Client: 200 {registry, username, secret, expires_at}
  end
```

See [harbor-registry-credentials.md](harbor-registry-credentials.md) for full details.

### OIDC SSO

```mermaid
sequenceDiagram
  participant Browser
  participant API as OpenLicensd API
  participant IdP

  Browser->>API: GET /api/v1/auth/oidc/login
  API-->>Browser: 302 to IdP + state/nonce/PKCE cookies
  Browser->>IdP: authorize
  IdP-->>Browser: 302 back with code
  Browser->>API: GET /api/v1/auth/oidc/callback
  API->>IdP: exchange code, verify ID token
  API->>API: validate provider identity and access policy
  API->>API: resolve active issuer + subject, or apply provisioning policy
  API-->>Browser: session + CSRF cookies, 302 to app
```

The `user_identities` table is authoritative; legacy `users.auth_provider` and `users.external_id` columns remain for compatibility and historical migration. Removing them requires a separate compatibility decision and migration. OIDC identities are resolved by issuer and subject. Optional provider claim mappings assign roles only when an account is created; access policies are checked at sign-in, and existing roles remain locally managed. See [oidc-sso.md](oidc-sso.md) for provider setup.

```mermaid
flowchart TD
  UI[Login] --> REG[Provider registry]
  REG --> TX[Browser-bound encrypted transaction]
  TX --> IDP[Identity provider]
  IDP --> TOKEN[Signature and token validation]
  TOKEN --> POLICY[Identity and email policy]
  POLICY --> ACCESS[Provider access policy]
  ACCESS --> IDENTITY[Resolve issuer and subject]
  IDENTITY --> STATE[Identity lifecycle checks]
  STATE --> PROVISION[Resolve or provision user]
  PROVISION --> SESSION[Attributed session]
```

```mermaid
erDiagram
  USERS ||--o{ USER_IDENTITIES : has
  USERS ||--o{ SESSIONS : owns
  USER_IDENTITIES o|--o{ SESSIONS : authenticates
  USER_IDENTITIES {
    string issuer
    string subject
    string state
  }
  OIDC_AUTH_TRANSACTIONS {
    string provider_id
    string purpose
    datetime expires_at
  }
```

Discovery supplies endpoints and signing keys. The transaction holds encrypted state, nonce, and PKCE verifier data bound to the browser and provider; it expires and is consumed once across replicas. Token verification precedes identity and access policy checks. Exact issuer/subject resolution and lifecycle checks precede provisioning; optional claim mappings apply only on creation. Session creation revalidates the user and identity atomically. Sensitive identity mutations require scoped fresh authentication and record audit events. See [security](oidc/security.md) and [scaling](scaling.md).

## HTTP routing

| Method | Path | Auth | Notes |
|--------|------|------|-------|
| `GET` | `/healthz` | None | Liveness (no dependency checks) |
| `GET` | `/readyz` | None | Readiness (PostgreSQL ping, 2s timeout) |
| `POST` | `/api/v1/auth/login` | None | Sets session cookies (when local login enabled) |
| `GET` | `/api/v1/auth/providers` | None | List enabled login methods |
| `GET` | `/api/v1/auth/oidc/login` | None | Start OIDC login (when enabled) |
| `GET` | `/api/v1/auth/oidc/callback` | None | OIDC callback (when enabled) |
| `POST` | `/api/v1/validate` | None | Public validation |
| `POST` | `/api/v1/registry-credentials` | None | Only when Harbor enabled |
| `POST` | `/api/v1/products` | Session | Create product |
| `GET` | `/api/v1/products` | Session | List products (paginated) |
| `GET` | `/api/v1/products/{id}` | Session | Get product by ID |
| `PATCH` | `/api/v1/products/{id}` | Session | Update product |
| `DELETE` | `/api/v1/products/{id}` | Session | Delete product |
| `POST` | `/api/v1/policies` | Session | Create policy |
| `GET` | `/api/v1/policies` | Session | List policies (paginated; `?product_id=` filter) |
| `GET` | `/api/v1/policies/{id}` | Session | Get policy by ID |
| `PATCH` | `/api/v1/policies/{id}` | Session | Update policy |
| `DELETE` | `/api/v1/policies/{id}` | Session | Delete policy |
| `POST` | `/api/v1/licenses` | Session | Create license |
| `GET` | `/api/v1/licenses` | Session | List licenses (paginated) |
| `GET` | `/api/v1/licenses/stats` | Session | License status counts |
| `GET` | `/api/v1/licenses/{id}` | Session | Get license by ID |
| `PATCH` | `/api/v1/licenses/{id}` | Session | Update license |
| `DELETE` | `/api/v1/licenses/{id}` | Session | Delete license |
| `PATCH` | `/api/v1/licenses/{id}/revoke` | Session | Revoke license |
| `PATCH` | `/api/v1/licenses/{id}/unrevoke` | Session | Unrevoke license |
| `GET` | `/api/v1/users` | Session or Bearer (admin) | List users (paginated) |
| `GET` | `/api/v1/users/{id}` | Session or Bearer (admin) | Get user by ID |
| `GET` | `/api/v1/api-tokens` | Session (admin) | List API tokens (paginated) |
| `POST` | `/api/v1/api-tokens` | Session (admin) | Create API token (raw value returned once) |
| `PATCH` | `/api/v1/api-tokens/{id}/revoke` | Session (admin) | Revoke API token |
| `DELETE` | `/api/v1/api-tokens/{id}` | Session (admin) | Delete API token |
| `*` | All other paths | None | Embedded SPA |

## Related

- [api.md](api.md) — API usage and curl examples
- [openapi.yaml](openapi.yaml) — full OpenAPI specification
- [configuration.md](configuration.md) — environment variables
- [AGENTS.md](../AGENTS.md) — development guidelines
