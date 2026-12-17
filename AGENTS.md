# AGENTS.md - AI Assistant Guidelines

This document provides context and guidelines for AI coding assistants working on the OpenLicensd project.

## Project Overview

**OpenLicensd** is an open source license server for creating, managing, and validating license keys. It ships as a single Go binary with an embedded Nuxt admin UI, backed by PostgreSQL. Published release binaries and container images target **Linux amd64 and arm64** only (see [docs/deployment.md](docs/deployment.md#platforms)); `make build` on other OSes is for local development.

### Key Purpose

- Generate and manage human-readable license keys (Crockford Base32 format)
- Provide a public validation endpoint for client applications
- Track license usage (validation count and last validated time)
- Enforce max concurrent machine activations per license key (policy default, per-license override)
- Optionally issue short-lived Harbor registry credentials to licensed clients
- Serve an admin UI for license management

## Architecture

### Backend (Go)

- **Location**: `server/cmd/openlicensd/` (main entry), `server/internal/` (core logic)
- **Module**: `github.com/alvarorg14/openlicensd/server`
- **Go version**: 1.27+
- **Key dependencies**: `go-chi/chi`, `golang-jwt/jwt`, `jackc/pgx`, `google/uuid`

### Frontend (Nuxt)

- **Location**: `ui/`
- **Framework**: Nuxt 4 (Vue 3), `@nuxt/ui` v4, TypeScript
- **Build output**: `server/internal/static/dist/` (embedded via `//go:embed`; git tracks a placeholder `index.html`, run `make ui` or GoReleaser to generate the full SPA)
- **Public assets**: `ui/public/` (favicon, self-hosted fonts)

### Documentation site (VitePress)

- **Location**: `docs/` (content) and `docs/.vitepress/` (site config)
- **Framework**: VitePress 1.x with `vitepress-openapi` for the embedded OpenAPI reference and `vitepress-mermaid-renderer` for Mermaid diagrams
- **Published at**: `https://alvarorg14.github.io/openlicensd/` (GitHub Pages via `.github/workflows/docs.yml`)
- **Content**: `docs/*.md` served in place; `README.md`, `QUICKSTART.md`, `CONTRIBUTING.md`, `CHANGELOG.md`, `COMPATIBILITY.md`, and `SUPPORT.md` included via VitePress file includes (no duplication)
- **Build**: `make docs-build` (or `cd docs && npm run docs:build`); `make docs-dev` for local preview

### Go SDK

- **Location**: `sdk/go/`
- **Module**: `github.com/alvarorg14/openlicensd/sdk/go`
- **Go version**: 1.27+
- **Dependencies**: stdlib only
- **Scope**: public validation API (`/validate`, `/registry-credentials`, health probes)
- **Release tags**: `sdk/go/vX.Y.Z` (independent from server tags)

### Brand & Design Tokens

- **Font**: Space Grotesk (self-hosted in `ui/public/fonts/`, Medium 500 for titles with `-0.02em` letter-spacing via `tracking-brand`)
- **Colors**: Custom `brand` (primary blue) and `navy` (neutral) scales defined in `ui/assets/css/main.css`
- **Primary**: `#2F6FFF` (brand-500), **Accent**: `#4D8DFF` (brand-400)
- **Neutrals**: Background `#F7F9FC`, Surface `#FFFFFF`, Border `#E6EBF3`, Secondary text `#6E7C93`, Primary text `#1A2238`, Dark Navy `#111C34`, Midnight `#1C2438`
- **Logo components**: `ui/components/BrandMark.vue`, `ui/components/BrandWordmark.vue` (inline SVGs with `currentColor` + accent `#2F6FFF`)
- **Source assets**: `docs/brand/` (mark/wordmark SVGs for light and dark, font files)
- **Nuxt UI config**: `ui/app.config.ts` sets `primary: 'brand'`, `neutral: 'navy'`

### Key Components

| Package | Path | Responsibility |
|---------|------|----------------|
| `api` | `server/internal/api/` | HTTP router, handlers, request/response types |
| `auth` | `server/internal/auth/` | Bcrypt login, session cookies, CSRF, Bearer API tokens, role middleware |
| `clientip` | `server/internal/clientip/` | Trusted-proxy aware client IP resolution |
| `config` | `server/internal/config/` | Environment variable loading and validation |
| `harbor` | `server/internal/harbor/` | Harbor v2 REST client for ephemeral robot accounts |
| `oidc` | `server/internal/oidc/` | OIDC provider clients, PKCE authorization code flow, ID token verification |
| `license` | `server/internal/license/` | Key generation, SHA-256 hashing, validation logic |
| `maintenance` | `server/internal/maintenance/` | Background tasks (expired session cleanup, optional audit log retention pruning) |
| `logging` | `server/internal/logging/` | Structured `slog` output, request-scoped loggers, HTTP request logging middleware |
| `metrics` | `server/internal/metrics/` | Prometheus registry, HTTP middleware, license validation and bounded OIDC flow metrics, pgxpool collector |
| `ratelimit` | `server/internal/ratelimit/` | Token bucket rate limiting for public, login, and authenticated endpoints; in-memory (default) or Postgres-backed shared buckets |
| `store` | `server/internal/store/` | PostgreSQL CRUD for products, policies, licenses, machines; validation recording; migrations |
| `static` | `server/internal/static/` | Embedded Nuxt SPA file server |
| `version` | `server/internal/version/` | Build version string injected via ldflags; exposed as `server_version` on `GET /api/v1/auth/me` |
| `openlicensd` | `sdk/go/` | Go client SDK for license validation |

### Helm Chart

- **Location**: `charts/openlicensd/`
- Deploys Deployment, Service, ServiceAccount, ConfigMap, Secret/ExternalSecret, optional Ingress, HorizontalPodAutoscaler, PodDisruptionBudget, NetworkPolicy, and ServiceMonitor
- `values.schema.json` rejects unknown Helm values keys (`additionalProperties: false` on defined objects), so removed keys such as `secret.data.databaseUrl` fail at install time instead of being silently ignored; `global` is the umbrella-chart exception (accepted but unused by templates)
- Default security: non-root (UID 65532), read-only root filesystem, distroless image
- Source `Chart.yaml` `version` / `appVersion` are `0.0.0-dev` placeholders; `.github/workflows/release.yml` stamps the packaged OCI chart from the git tag (`helm package --version/--app-version`)

### Version placeholders

Like the Go binary's `"dev"` default (`server/internal/version/version.go`), source-tree metadata versions are placeholders stamped at release:

| File | Git value | Stamped at release |
|------|-----------|-------------------|
| `charts/openlicensd/Chart.yaml` | `0.0.0-dev` | Helm chart job (`helm package --version/--app-version`) |
| `docs/openapi.yaml` `info.version` | `0.0.0-dev` | Release job (`sed` + GoReleaser `extra_files`) |
| Go `version.Version` | `"dev"` | ldflags (Makefile / GoReleaser) |

Do not commit version bumps to `main` after each publish.

## Data Flow

```
1. Admin logs in via UI or API → receives session cookie (httpOnly) + CSRF cookie; OIDC provisioning initializes the account display profile; subsequent logins preserve the account name and existing picture, filling an empty picture once from the ID token. Automation uses scoped API tokens via `Authorization: Bearer` (no CSRF)
2. Admin creates products and policies → defines expiration rules per product
3. Admin creates license (product + policy required) → server generates key, derives expiry from policy, stores SHA-256 hash, returns raw key once
4. Client validates key → POST /api/v1/validate (optional product code) → hash lookup → validation result
5. Admin lists resources → GET /api/v1/licenses|products|policies|users|api-tokens|audit-events with server-side pagination, search, filters, and sorting
6. Successful admin mutations append an audit event (actor, action, resource, IP, user agent) to `audit_events`; admins read the log via GET /api/v1/audit-events or the Audit Log UI page
7. (Optional) Client requests Harbor credentials → validate key → create robot → return credentials
8. UI dev server proxies /api to Go server on :8080; production embeds static files in binary
9. Structured JSON logs (configurable via `OPENLICENSD_LOG_LEVEL` / `OPENLICENSD_LOG_FORMAT`) include a `request_id` on every HTTP request and handler log line for correlation
10. Prometheus metrics (configurable via `OPENLICENSD_METRICS_ENABLED` / `OPENLICENSD_METRICS_ADDR`) are served on a dedicated listener at `/metrics`, separate from the API/UI port
11. Rate limiting uses token buckets: public and login scopes key by client IP; authenticated admin routes key by user ID or API token ID after auth. With `OPENLICENSD_RATE_LIMIT_BACKEND=postgres`, buckets are shared across replicas via PostgreSQL
12. API response timestamps are RFC3339 strings at second precision (UTC); response DTOs format `time.Time` via `formatRFC3339` in `server/internal/api/time.go`
13. UI sidebar (collapsible via `UDashboardSidebar`, state persisted in a cookie) shows deployed server version and OIDC profile photo from `GET /api/v1/auth/me` (`server_version`, `picture_url` fields)
14. OIDC can use a legacy default provider or multiple named providers. Browser-bound encrypted login transactions are stored in PostgreSQL and consumed once; OIDC sessions record the provider alias and identity ID.
15. Operators can run `openlicensd admin recover --email ADDRESS --password-stdin` to create an audited local recovery administrator without modifying existing users. Users manage external identities in Account security. Linking requires a scoped, one-use fresh authentication proof and a browser-bound OIDC flow with explicit same-origin confirmation; unlinking reserves the detached identity, protects the last usable authentication method and revokes identity sessions. Administrators can revoke, restore or release identities and revoke user sessions. Sessions have inactivity and absolute expirations.
16. Provider-scoped OIDC role mappings consume validated `roles` or `groups` ID-token claims only when an account is created. Optional access policies are checked on each sign-in; missing, malformed, or overage claims cannot satisfy them.
15. Health probes: `GET /healthz` is liveness (no dependency checks); `GET /readyz` is readiness (PostgreSQL ping, 2s timeout). Kubernetes and the Helm chart map liveness/readiness/startup to these paths.
```

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `OPENLICENSD_ADDR` | `:8080` | HTTP listen address |
| `OPENLICENSD_DATABASE_HOST` | **required** | PostgreSQL host |
| `OPENLICENSD_DATABASE_PORT` | `5432` | PostgreSQL port |
| `OPENLICENSD_DATABASE_USER` | **required** | PostgreSQL user |
| `OPENLICENSD_DATABASE_PASSWORD` | — | PostgreSQL password |
| `OPENLICENSD_DATABASE_NAME` | **required** | PostgreSQL database name |
| `OPENLICENSD_DATABASE_SSLMODE` | `require` | PostgreSQL `sslmode` |
| `OPENLICENSD_DATABASE_OPTIONS` | — | Optional libpq keyword/value pairs |
| `OPENLICENSD_DATABASE_MAX_CONNS` | `0` | Maximum pool connections (`0` = pgx default) |
| `OPENLICENSD_DATABASE_MIN_CONNS` | `0` | Minimum pool connections (`0` = pgx default) |
| `OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES` | `0` | Idle connection lifetime in minutes (`0` = pgx default) |
| `OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS` | `0` | PostgreSQL statement timeout in seconds (`0` = server default) |
| `OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL` | — | Seed first admin when users table is empty |
| `OPENLICENSD_BOOTSTRAP_ADMIN_NAME` | `Administrator` | Display name for bootstrap admin |
| `OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH` | — | Bcrypt hash for bootstrap admin password |
| `OPENLICENSD_SESSION_TTL_HOURS` | `24` | Session inactivity lifetime in hours |
| `OPENLICENSD_SESSION_MAX_LIFETIME_HOURS` | `168` | Absolute session lifetime in hours |
| `OPENLICENSD_REQUEST_TIMEOUT_SECONDS` | `30` | Per-request context deadline in seconds (`0` disables) |
| `OPENLICENSD_REQUEST_BODY_MAX_BYTES` | `1048576` | Maximum HTTP request body size in bytes |
| `OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES` | `60` | Interval for deleting expired/revoked sessions (`0` disables) |
| `OPENLICENSD_AUDIT_RETENTION_DAYS` | `0` | Delete audit events older than this many days (`0` disables; requires cleanup interval > 0) |
| `OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES` | `1440` | Interval for audit retention pruning when retention days > 0 (`0` disables the background job) |
| `OPENLICENSD_COOKIE_SECURE` | `true` | Set `Secure` flag on session cookies |
| `OPENLICENSD_LOCAL_LOGIN_ENABLED` | `true` | Allow email/password login |
| `OPENLICENSD_LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn`, or `error` |
| `OPENLICENSD_LOG_FORMAT` | `json` | Log output format: `json` or `text` |
| `OPENLICENSD_METRICS_ENABLED` | `true` | Enable Prometheus `/metrics` on a dedicated listener |
| `OPENLICENSD_METRICS_ADDR` | `:9090` | Metrics listen address (must differ from `OPENLICENSD_ADDR`) |
| `OPENLICENSD_TRUSTED_PROXIES` | — | Trusted proxy IPs/CIDRs for client IP resolution |
| `OPENLICENSD_RATE_LIMIT_ENABLED` | `true` | Enable rate limiting on public, login, and authenticated endpoints |
| `OPENLICENSD_RATE_LIMIT_BACKEND` | `memory` | Rate limit backend: `memory` (per-replica) or `postgres` (shared across replicas) |
| `OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE` | `600` | Sustained rate for `/validate` and `/registry-credentials` |
| `OPENLICENSD_RATE_LIMIT_PUBLIC_BURST` | `60` | Burst capacity for public endpoints |
| `OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE` | `30` | Sustained rate for login and OIDC endpoints |
| `OPENLICENSD_RATE_LIMIT_LOGIN_BURST` | `10` | Burst capacity for login endpoints |
| `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE` | `300` | Sustained rate for authenticated admin endpoints (per user or API token) |
| `OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST` | `60` | Burst capacity for authenticated admin endpoints |
| `OPENLICENSD_RATE_LIMIT_IDLE_MINUTES` | `10` | Minutes before unused rate limit buckets are evicted |
| `OPENLICENSD_RATE_LIMIT_FAIL_OPEN` | `true` | When `OPENLICENSD_RATE_LIMIT_BACKEND=postgres`, allow requests if the bucket store errors (`true`, default) or deny with `429` (`false`) |
| `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE` | `false` | Revoke OIDC sessions for no longer configured issuers |
| `OPENLICENSD_OIDC_ENABLED` | `false` | Enable OIDC SSO |
| `OPENLICENSD_OIDC_PROVIDERS` | — | Ordered named OIDC providers; provider-specific variables use an uppercase ID prefix |
| `OPENLICENSD_OIDC_LEGACY_ISSUER` | — | One-time confirmed historical OIDC issuer for identity migration |
| `OPENLICENSD_OIDC_PROVIDER_TYPE` | `generic` | OIDC provider adapter |
| `OPENLICENSD_OIDC_IDENTITY_POLICY` | `verified_email` | Identity policy; `trusted_issuer` is Entra-only |
| `OPENLICENSD_OIDC_EMAIL_AUTHORITY` | `none` | Email authority; Google inferred for Google issuer |
| `OPENLICENSD_OIDC_TENANT_ID` | — | Entra tenant UUID |
| `OPENLICENSD_OIDC_AUTO_PROVISION` | `true` | Provision new OIDC users |
| `OPENLICENSD_OIDC_AUTO_LINK_BY_EMAIL` | `false` | Link eligible local accounts using authoritative email |
| `OPENLICENSD_OIDC_ADMIN_SUBJECTS` | — | Administrator subject selectors |
| `OPENLICENSD_OIDC_ADMIN_OBJECT_IDS` | — | Entra administrator Object IDs |
| `OPENLICENSD_OIDC_ROLE_SYNC` | `on_create` | Assign mapped roles only on account creation |
| `OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM` | — | Trusted `roles` or `groups` claim for role mapping |
| `OPENLICENSD_OIDC_ROLE_MAPPING` | — | JSON object mapping claim values to application roles |
| `OPENLICENSD_OIDC_ACCESS_POLICY_CLAIM` | — | Optional `roles` or `groups` sign-in allowlist claim |
| `OPENLICENSD_OIDC_ACCESS_ALLOWED_VALUES` | — | Comma-separated accepted values for that claim |
| `OPENLICENSD_OIDC_ISSUER_URL` | — | OIDC issuer URL (required when enabled) |
| `OPENLICENSD_OIDC_CLIENT_ID` | — | OAuth client ID (required when enabled) |
| `OPENLICENSD_OIDC_CLIENT_SECRET` | — | OAuth client secret (required when enabled) |
| `OPENLICENSD_OIDC_REDIRECT_URL` | — | OIDC callback URL (required when enabled) |
| `OPENLICENSD_HARBOR_ENABLED` | `false` | Enable Harbor credentials endpoint |
| `OPENLICENSD_HARBOR_URL` | — | Harbor base URL (required when enabled) |
| `OPENLICENSD_HARBOR_ADMIN_USERNAME` | — | Harbor admin username |
| `OPENLICENSD_HARBOR_ADMIN_PASSWORD` | — | Harbor admin password |
| `OPENLICENSD_HARBOR_PROJECTS` | — | Comma-separated project namespaces |
| `OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS` | `1` | Robot lifetime in days |
| `OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX` | `openlicensd` | Robot name prefix |
| `OPENLICENSD_HARBOR_INSECURE_SKIP_VERIFY` | `false` | Skip TLS verification |
| `OPENLICENSD_HARBOR_DEBUG` | `false` | Harbor debug logging |

## Key Files

| File | Purpose |
|------|---------|
| `server/cmd/openlicensd/main.go` | Entry point: config, store, HTTP server, graceful shutdown |
| `server/internal/api/server.go` | Router, login, health probes, shared helpers |
| `server/internal/api/listing.go` | Shared list query parsing and paginated response envelope |
| `server/internal/api/licenses.go` | License handlers |
| `server/internal/api/products.go` | Product handlers |
| `server/internal/api/policies.go` | Policy handlers |
| `server/internal/api/api_tokens.go` | API token handlers |
| `server/internal/api/audit.go` | Audit capture middleware and route map |
| `server/internal/api/audit_events.go` | Audit event list handler |
| `server/internal/api/validate.go` | Validation and registry credentials handlers |
| `server/internal/api/oidc.go` | OIDC login and callback handlers |
| `server/internal/auth/auth.go` | Session auth, Bearer API tokens, CSRF, role middleware |
| `server/internal/harbor/harbor.go` | Harbor robot creation and cleanup |
| `server/internal/oidc/oidc.go` | OIDC discovery, PKCE, ID token verification |
| `server/internal/license/license.go` | Key generation and validation |
| `server/internal/store/listing.go` | Shared list query building for paginated store queries |
| `server/internal/store/store.go` | PostgreSQL operations |
| `server/internal/store/api_tokens.go` | API token CRUD |
| `server/internal/store/audit_events.go` | Append-only audit event storage |
| `server/internal/store/migrations/` | SQL migrations (run on startup) |
| `ui/nuxt.config.ts` | Nuxt config, API proxy in dev |
| `charts/openlicensd/values.yaml` | Helm defaults |
| `docs/openapi.yaml` | OpenAPI 3.1 specification |
| `docs/.vitepress/config.ts` | VitePress site config (nav, sidebar, GitHub Pages base path) |
| `.github/pull_request_template.md` | Default GitHub PR description template |
| `CHANGELOG.md` | In-repo server version history (Keep a Changelog) |
| `COMPATIBILITY.md` | API stability, SemVer scope, and deprecation policy for `/api/v1` (from v1.0.0) |
| `.goreleaser.yaml` | Release and container image publishing |

## Development Workflow

Use `make` targets as the canonical development commands:

```bash
make help          # List all targets
make dev-db        # Start PostgreSQL via Docker Compose (docker-compose.yml)
make dev-db-reset  # Reset local PostgreSQL volume (required when schema changes)
make dev-server    # Run Go API server (loads .env)
make dev-ui        # Run Nuxt dev server
make docs-dev      # Run VitePress docs dev server
make docs-build    # Build VitePress docs site
cd docs && npm run test:docs  # Browser smoke test after docs-build
make stack-up      # Start Postgres + openlicensd from GHCR (docker-compose.stack.yml)
make stack-down    # Stop full stack (ARGS=-v to drop its data)
make stack-logs    # Tail full stack logs
make ui            # Build static UI into server/internal/static/dist
make server        # Build binary to bin/openlicensd
make build         # ui + server
make test          # Go tests (loads .env if present)
make test-sdk      # Go SDK tests
make test-ui       # Playwright E2E tests (requires Postgres, build, Chromium)
make test-ui-unit  # Frontend unit tests (Node 24)
make lint          # go vet + golangci-lint + ESLint (same as CI)
make lint-server   # go vet + golangci-lint
make lint-ui       # ESLint
make typecheck-ui  # Nuxt typecheck (first run npm ci in ui and ui/typecheck)
make lint-sdk      # go vet + golangci-lint on sdk/go
make vuln          # govulncheck
make hash-password # Bcrypt hash CLI
make release       # Local GoReleaser release
```

### Prerequisites

- Go 1.27+
- Node.js 24+
- Docker (for local PostgreSQL)
- golangci-lint v2.12.2 (installed automatically by `make lint-server`)
- Helm 3 (for chart validation)

## Testing Conventions

- Standard library `testing` only (no testify)
- Table-driven tests where appropriate
- Test files live beside source: `*_test.go`
- API tests require a live PostgreSQL instance (`OPENLICENSD_TEST_DATABASE_URL`)
- Server tests run with `-p 1` because all packages share one PostgreSQL instance (see `make test` and CI)
- Run: `make test` or `cd server && go test -p 1 ./...`
- UI E2E tests live in `ui/e2e/` (Playwright, Chromium): admin happy path, RBAC, license revoke/delete, and audit log. Run `make test-ui` after `make build` and `cd ui && npm run test:e2e:install`; requires Postgres and bootstrap admin from `.env`

## CI & Release

Every workflow under `.github/workflows/` declares a top-level `permissions:` block with `contents: read` (or narrower) so `GITHUB_TOKEN` is not inherited from the repository default. Jobs that publish releases, upload SARIF, deploy Pages, or push OCI artifacts declare the additional write scopes they need.

Every `uses:` reference in workflow files is pinned to a full commit SHA with a `# vX.Y.Z` comment (for example `actions/checkout@<sha> # v7`). Renovate's `helpers:pinGitHubActionDigests` preset keeps those digests current.

### CI (`.github/workflows/ci.yml`)

Triggers on push/PR to `main` (skips when only SDK-owned paths change; see path filters in the workflow):

| Job | Command |
|-----|---------|
| Server | `make lint-server`, `go test` (with coverage upload to Codecov), `go build` |
| UI | `npm ci` in `ui/` and `ui/typecheck/`, `make lint-ui`, `make typecheck-ui`, `make test-ui-unit`, `npm run generate` |

The UI job runs `nuxt typecheck` using an isolated `vue-tsc` and TypeScript-native bridge under `ui/typecheck/`. The app retains its TypeScript 7 dependency. `ui/scripts/typecheck.mjs` verifies that the bridge's pinned tsgo version matches the installed app TypeScript version; update both together. The bridge requires glibc 2.35 or newer on Linux.
| E2E | `make ui`, `make server`, Playwright E2E (happy path, RBAC, revoke/delete, audit log) |
| GoReleaser | `goreleaser check`, snapshot release |
| Helm | `helm lint`, `helm template`, `helm package` |
| OpenAPI | pinned `@redocly/cli` lint of `docs/openapi.yaml`; response-shape contract tests run in the Server job (`TestOpenAPIContract` in `server/internal/api/openapi_contract_test.go`) |
| Publish development build | After the server CI jobs pass on an eligible push to `main`, publishes the signed and attested Linux amd64/arm64 GHCR image and matching Helm OCI chart as `X.Y.Z-dev.g<FULL_COMMIT_SHA>`, based on the latest stable server release published at run creation. The job summary lists both digests. |

### Docs (`.github/workflows/docs.yml`)

Triggers on push/PR to `main` when `docs/**`, root guides, or the workflow file change:

| Job | Command |
|-----|---------|
| Build | `npm ci`, `npm run docs:build`, Playwright Chromium diagram smoke test in `docs/` |
| Deploy | GitHub Pages (push to `main` only) |

### SDK CI (`.github/workflows/sdk-ci.yml`)

Triggers on push/PR to `main` when `sdk/**` or the workflow file changes:

| Job | Command |
|-----|---------|
| Go SDK | `make lint-sdk`, `go test` (with coverage upload to Codecov) (Go 1.27) |

### Vulnerability scanning (`.github/workflows/vuln.yml`)

Runs [`govulncheck`](https://go.dev/security/vuln/) separately from CI:

| Trigger | Purpose |
|---------|---------|
| Weekly schedule (Mondays 06:00 UTC) | Catch new CVEs without a commit |
| `workflow_dispatch` | Manual on-demand scan |
| Pull request to `main` | Early visibility (non-blocking) |

### CodeQL (`.github/workflows/codeql.yml`)

Runs [CodeQL](https://codeql.github.com/) static analysis separately from CI and govulncheck:

| Trigger | Purpose |
|---------|---------|
| Weekly schedule (Mondays 06:00 UTC) | Catch new query findings without a commit |
| `workflow_dispatch` | Manual on-demand scan |
| Push / pull request to `main` | Upload SARIF to GitHub code scanning |

Languages: Go (`server/` and `sdk/go/` via manual `go build`) and TypeScript/JavaScript (`ui/`). Config: `.github/codeql/codeql-config.yml`.

### Trivy (`.github/workflows/trivy.yml`)

Runs [Trivy](https://trivy.dev/) container image scanning separately from CI, CodeQL, and govulncheck:

| Trigger | Purpose |
|---------|---------|
| Weekly schedule (Mondays 06:00 UTC) | Re-scan `ghcr.io/alvarorg14/openlicensd:latest` |
| `workflow_dispatch` | Manual on-demand scan of GHCR `latest` |
| Pull request to `main` | Build `Dockerfile` and upload SARIF to GitHub code scanning |

Release workflow (`.github/workflows/release.yml`) also scans the published GHCR image after GoReleaser completes. Trivy, Cosign, and `actions/attest` references are pinned to commit SHAs like all other workflow actions.

### SBOM generation (Syft)

Server releases attach SPDX JSON SBOMs generated by [Syft](https://github.com/anchore/syft):

| Trigger | Purpose |
|---------|---------|
| GoReleaser `sboms` pipe (`.goreleaser.yaml`) | SPDX SBOM per linux archive; included in `checksums.txt` |
| Release workflow post-publish step | SPDX SBOM per GHCR image platform (`linux/amd64`, `linux/arm64`) uploaded to the GitHub release |
| CI GoReleaser snapshot (`.github/workflows/ci.yml`) | Verifies archive SBOM generation on every PR |

Syft is pinned in workflow files; Renovate proposes updates. Local `make release` requires Syft on `PATH`.

### Image signing and provenance (Cosign)

Server releases sign the published GHCR multi-arch image digest with keyless [Cosign](https://github.com/sigstore/cosign) and attach a GitHub Artifact Attestation with SLSA build provenance via [`actions/attest`](https://github.com/actions/attest):

| Trigger | Purpose |
|---------|---------|
| Release workflow post-publish step (`.github/workflows/release.yml`) | `cosign sign` on the GHCR index digest; `actions/attest@v4` with `push-to-registry: true` |

Cosign is pinned in the release workflow; Renovate proposes updates. Verification commands are documented in [docs/deployment.md](docs/deployment.md#releases) and [README.md](README.md).

### Dependency updates (Renovate)

[Renovate](https://docs.renovatebot.com/) is configured in [`renovate.json`](renovate.json) to propose updates for Go modules, npm packages, Docker base images, and GitHub Actions (including digest bumps via `helpers:pinGitHubActionDigests`). Non-major updates are grouped per ecosystem (server Go modules, SDK Go modules, UI npm, docs npm, Docker base images, and CI dependencies) and opened on a weekly Monday schedule, with at most ten PRs open at once. Major upgrades stay in separate PRs. npm updates wait three days after publish before they are eligible. The OpenAPI CI job pins `@redocly/cli` via a custom regex manager. Grouped and major pull requests still receive exactly one of `dependencies` or `ci` to satisfy the PR policy below.

### PR Policy (`.github/workflows/pr-policy.yml`)

New pull requests are pre-filled from [`.github/pull_request_template.md`](.github/pull_request_template.md). Pull requests must carry **exactly one** label:

- `breaking-change`, `feature`, `enhancement`, `bug`, `dependencies`, `documentation`, `deprecations`, `ci`

### Release Drafter

On push to `main`, maintains draft releases for the server and Go SDK independently. Each drafter workflow uses path filters aligned with SDK-owned vs server paths (`Makefile` is server-owned):

| Draft | Workflow | Config | Tag format |
|-------|----------|--------|------------|
| Server (stable + prerelease) | `.github/workflows/release-drafter.yml` | `release-drafter-template.yml` | `vX.Y.Z`, `vX.Y.Z-rc.N` |
| Go SDK (stable + prerelease) | `.github/workflows/sdk-release-drafter.yml` (`latest: false`) | `release-drafter-sdk.yml` | `sdk/go/vX.Y.Z`, `sdk/go/vX.Y.Z-rc.N` |

SDK drafts include pull requests that touched SDK-owned paths (`sdk/**`, `docs/sdk/**`, and SDK workflow/config files). Pure SDK-only PRs are excluded from server drafts via `pre-exclude` in `release-drafter-template.yml`. Before publishing a server release, copy the draft body into [`CHANGELOG.md`](CHANGELOG.md) (see [CONTRIBUTING.md](CONTRIBUTING.md#server)). GoReleaser generates a commit-based changelog as a fallback for empty GitHub release bodies; `release.mode: keep-existing` in `.goreleaser.yaml` preserves Release Drafter notes on publish.

### Release (`.github/workflows/release.yml`)

On GitHub release publish (server tags only — SDK releases are excluded):

- GoReleaser builds Linux amd64/arm64 binaries and pushes `ghcr.io/alvarorg14/openlicensd` (`linux/amd64`, `linux/arm64`)
- Release job stamps `docs/openapi.yaml` `info.version` from the tag and attaches it to the GitHub release
- Syft generates SPDX JSON SBOMs for release archives (via GoReleaser) and GHCR image platforms (uploaded after publish)
- Cosign signs the published GHCR image digest; `actions/attest` publishes SLSA build provenance to GHCR
- Helm chart packaged and pushed to `oci://ghcr.io/alvarorg14/charts` (separate job with `needs: release`; `--version/--app-version` from tag)

### SDK Release (`.github/workflows/sdk-release.yml`)

On GitHub release publish (SDK tags only — server releases are excluded):

- Runs `make lint-sdk` and `make test-sdk`
- Warms the Go module proxy for pkg.go.dev

SDK and server versions are independent. Server tags use a `v` prefix (`v1.0.0`); SDK tags use the Go module format (`sdk/go/v1.0.0`). SDK releases must not be marked GitHub Latest — the drafter sets `latest: false`; uncheck **Set as the latest release** when publishing an SDK draft.

## Quality Assurance Requirements

**Every change MUST pass these checks before completion:**

### 1. Linting (MANDATORY)

- Run `make lint` — must pass (runs `lint-server` + `lint-ui` + `lint-sdk`, same as CI)
- Server: `make lint-server` (`go vet` + `golangci-lint`)
- UI: `make lint-ui` (ESLint)
- SDK: `make lint-sdk` (`go vet` + `golangci-lint` on `sdk/go`)

### 2. Build (MANDATORY)

- `make build` must succeed
- Never commit code that doesn't build

### 3. Testing (MANDATORY)

- `make test` must pass
- Do NOT skip or delete tests to make them pass
- Add tests for new features when appropriate

### 4. Documentation (MANDATORY)

- Update `README.md` for user-facing changes
- Update `QUICKSTART.md` if install/verify steps change
- Update `docs/openapi.yaml` if API changes
- Update `docs/sdk/go.md` if SDK behavior changes
- Update `AGENTS.md` for architectural changes
- Run `make docs-build` when documentation content or site config changes
- Update Helm chart README if values change

### Pre-Commit Checklist

- [ ] `make lint` passes
- [ ] `make build` succeeds
- [ ] `make test` passes
- [ ] Documentation updated where needed
- [ ] PR has exactly one policy label
- [ ] Conventional commit message used when possible

## Code Style

- **Go**: Follow standard Go conventions, use `gofmt`
- **TypeScript/Vue**: Follow Nuxt and ESLint conventions
- **Error handling**: Always handle errors; use `log.Printf` for server logging
- **Context**: Use `context.Context` for database and HTTP operations

## Important Warnings

**DO NOT**:

- Commit code that doesn't build or pass tests
- Skip linting, testing, or documentation updates
- Open public issues for security vulnerabilities (use private advisories)
- Store plaintext passwords or full license keys in the database
- Mark tasks complete without verification

**DO**:

- Use `make` targets for development
- Add tests for new logic in `server/internal/`
- Update `docs/openapi.yaml` when changing API endpoints or schemas
- Update docs when behavior or configuration changes
- Use conventional commits (`feat:`, `fix:`, `docs:`, etc.)

## Related Documentation

- [README.md](README.md) — User-facing overview and reference
- [QUICKSTART.md](QUICKSTART.md) — Get running in minutes
- [docs/](docs/) — API spec, architecture, comparison with alternatives, configuration, deployment, upgrade, backup/restore, scaling, troubleshooting, OIDC SSO, Harbor
- [CONTRIBUTING.md](CONTRIBUTING.md) — Contributor workflow
- [COMPATIBILITY.md](COMPATIBILITY.md) — API stability and deprecation policy
- [SUPPORT.md](SUPPORT.md) — Support channels and version guidance
- [SECURITY.md](SECURITY.md) — Security policy, supported versions, EOL schedule, and vulnerability reporting
