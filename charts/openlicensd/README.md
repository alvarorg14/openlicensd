# openlicensd

Open source license server for creating and validating license keys

![Version: 0.0.0-dev](https://img.shields.io/badge/Version-0.0.0--dev-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.0.0-dev](https://img.shields.io/badge/AppVersion-0.0.0--dev-informational?style=flat-square)
![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-informational?style=flat-square)

## Installing

Requires an external **PostgreSQL 16+** database. The chart does not bundle a database. See [upgrade](https://github.com/alvarorg14/openlicensd/blob/main/docs/upgrade.md), [backup and restore](https://github.com/alvarorg14/openlicensd/blob/main/docs/backup-restore.md), [scaling](https://github.com/alvarorg14/openlicensd/blob/main/docs/scaling.md), and [troubleshooting](https://github.com/alvarorg14/openlicensd/blob/main/docs/troubleshooting.md) for operator-owned upgrade, backup, HA, and diagnostic procedures.

Published GHCR application images (`ghcr.io/alvarorg14/openlicensd`) are signed with keyless Cosign and include SLSA build provenance attestations. See [deployment releases](https://github.com/alvarorg14/openlicensd/blob/main/docs/deployment.md#releases) for verification commands.

```bash
helm install openlicensd oci://ghcr.io/alvarorg14/charts/openlicensd \
  --version X.Y.Z \
  --namespace openlicensd \
  --create-namespace \
  --set config.bootstrapAdmin.email=admin@example.com \
  --set config.database.host=postgres.example.com \
  --set config.database.port=5432 \
  --set config.database.name=openlicensd \
  --set config.database.user=openlicensd \
  --set config.database.sslmode=require \
  --set secret.data.databasePassword='change-me' \
  --set secret.data.bootstrapAdminPasswordHash='$2a$10$...'
```

Use an existing Secret:

```bash
helm install openlicensd oci://ghcr.io/alvarorg14/charts/openlicensd \
  --namespace openlicensd \
  --create-namespace \
  --set secret.mode=existing \
  --set secret.existingSecret=openlicensd-credentials
```

Use External Secrets Operator:

```bash
helm install openlicensd oci://ghcr.io/alvarorg14/charts/openlicensd \
  --namespace openlicensd \
  --create-namespace \
  --set secret.mode=externalSecrets \
  --set secret.externalSecrets.secretStoreRef.name=my-secret-store \
  --set-json 'secret.externalSecrets.remoteRefs=[{"secretKey":"OPENLICENSD_DATABASE_PASSWORD","remoteRef":{"key":"openlicensd/database","property":"password"}},{"secretKey":"OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH","remoteRef":{"key":"openlicensd/admin","property":"passwordHash"}}]'
```

For local development, install from the chart source. Set `image.tag` — git `Chart.yaml` uses a `0.0.0-dev` placeholder:

```bash
helm install openlicensd ./charts/openlicensd \
  --namespace openlicensd \
  --create-namespace \
  --set image.tag=X.Y.Z \
  -f charts/openlicensd/ci/test-values.yaml
```

## Deployment strategy

`strategy.type` defaults to `RollingUpdate`. Set it to `Recreate` for a controlled historical OIDC upgrade; this stops the old Deployment pods before new ones start and causes downtime. Stop independent old workloads and suspend autoscaling and GitOps reconciliation as described in the [upgrade runbook](https://github.com/alvarorg14/openlicensd/blob/main/docs/upgrade.md#historical-oidc-identity-upgrade-migration-016). Recreate alone cannot stop other writers.

## Health probes

The Deployment configures Kubernetes probes against the HTTP port:

| Probe | Path | Purpose |
|-------|------|---------|
| Liveness | `/healthz` | Process is alive (no dependency checks) |
| Readiness | `/readyz` | PostgreSQL is reachable |
| Startup | `/readyz` | Allows migrations to finish before liveness begins |

Liveness must not ping the database: a transient Postgres outage would restart pods instead of removing them from the load balancer. Readiness and startup use `/readyz`, which runs a lightweight `Store.Ping` with a 2-second timeout.

## Umbrella charts

This chart may be installed as a Helm dependency. Parent charts often set shared keys under `global`; `values.schema.json` accepts `global` for that case. Templates do not read `.Values.global`.

## Values
| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` | Affinity rules for pod assignment |
| autoscaling.annotations | object | `{}` | Annotations to add to the HorizontalPodAutoscaler |
| autoscaling.behavior | object | `{}` | HPA scaling behavior (scaleUp/scaleDown policies) |
| autoscaling.enabled | bool | `false` | Create a HorizontalPodAutoscaler for OpenLicensd pods |
| autoscaling.maxReplicas | int | `5` | Maximum replicas when autoscaling is enabled |
| autoscaling.minReplicas | int | `1` | Minimum replicas when autoscaling is enabled |
| autoscaling.targetCPUUtilizationPercentage | int | `80` | Target average CPU utilization percentage. Leave empty to omit the CPU metric. |
| autoscaling.targetMemoryUtilizationPercentage | string | `""` | Target average memory utilization percentage. Leave empty to omit the memory metric. |
| config.addr | string | `":8080"` | HTTP listen address (maps to OPENLICENSD_ADDR) |
| config.auditCleanupIntervalMinutes | int | `1440` | Interval in minutes for audit retention pruning when retention days > 0 (maps to OPENLICENSD_AUDIT_CLEANUP_INTERVAL_MINUTES) |
| config.auditRetentionDays | int | `0` | Delete audit events older than this many days; 0 disables (maps to OPENLICENSD_AUDIT_RETENTION_DAYS) |
| config.bootstrapAdmin.email | string | `""` | Email for the first admin user seeded on empty database (maps to OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL) |
| config.bootstrapAdmin.name | string | `"Administrator"` | Display name for the bootstrap admin (maps to OPENLICENSD_BOOTSTRAP_ADMIN_NAME) |
| config.cookieSecure | bool | `true` | Set Secure flag on session cookies (maps to OPENLICENSD_COOKIE_SECURE) |
| config.database.host | string | `""` | PostgreSQL host (maps to OPENLICENSD_DATABASE_HOST) |
| config.database.maxConnIdleMinutes | int | `0` | Close idle connections after this many minutes; 0 uses pgx default (maps to OPENLICENSD_DATABASE_MAX_CONN_IDLE_MINUTES) |
| config.database.maxConns | int | `0` | Maximum pool connections; 0 uses pgx default (maps to OPENLICENSD_DATABASE_MAX_CONNS) |
| config.database.minConns | int | `0` | Minimum pool connections; 0 uses pgx default (maps to OPENLICENSD_DATABASE_MIN_CONNS) |
| config.database.name | string | `""` | PostgreSQL database name (maps to OPENLICENSD_DATABASE_NAME) |
| config.database.options | string | `""` | Optional libpq keyword/value pairs (maps to OPENLICENSD_DATABASE_OPTIONS) |
| config.database.port | int | `5432` | PostgreSQL port (maps to OPENLICENSD_DATABASE_PORT) |
| config.database.sslmode | string | `"require"` | PostgreSQL sslmode (maps to OPENLICENSD_DATABASE_SSLMODE) |
| config.database.statementTimeoutSeconds | int | `0` | PostgreSQL statement_timeout in seconds; 0 leaves server default (maps to OPENLICENSD_DATABASE_STATEMENT_TIMEOUT_SECONDS) |
| config.database.user | string | `""` | PostgreSQL user (maps to OPENLICENSD_DATABASE_USER) |
| config.harbor.debug | bool | `false` | Log Harbor API requests/responses (maps to OPENLICENSD_HARBOR_DEBUG) |
| config.harbor.enabled | bool | `false` | Enable Harbor registry credentials endpoint |
| config.harbor.insecureSkipVerify | bool | `false` | Skip TLS verification for Harbor (maps to OPENLICENSD_HARBOR_INSECURE_SKIP_VERIFY) |
| config.harbor.projects | string | `""` | Comma-separated Harbor project namespaces (maps to OPENLICENSD_HARBOR_PROJECTS) |
| config.harbor.robotDurationDays | int | `1` | Robot account lifetime in days (maps to OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS) |
| config.harbor.robotNamePrefix | string | `"openlicensd"` | Prefix for generated robot account names (maps to OPENLICENSD_HARBOR_ROBOT_NAME_PREFIX) |
| config.harbor.url | string | `""` | Harbor base URL (maps to OPENLICENSD_HARBOR_URL) |
| config.localLoginEnabled | bool | `true` |  |
| config.log.format | string | `"json"` | Log output format: json or text (maps to OPENLICENSD_LOG_FORMAT) |
| config.log.level | string | `"info"` | Log level: debug, info, warn, or error (maps to OPENLICENSD_LOG_LEVEL) |
| config.metrics.addr | string | `":9090"` | Metrics listen address (maps to OPENLICENSD_METRICS_ADDR) |
| config.metrics.enabled | bool | `true` | Enable Prometheus /metrics on a dedicated listener (maps to OPENLICENSD_METRICS_ENABLED) |
| config.oidc.accessPolicy | object | `{}` | Optional roles or groups allowlist enforced on every OIDC login |
| config.oidc.adminEmails | string | `""` | Comma-separated admin emails on first SSO login (maps to OPENLICENSD_OIDC_ADMIN_EMAILS) |
| config.oidc.adminObjectIds | string | `""` | Comma-separated Entra administrator Object IDs |
| config.oidc.adminSubjects | string | `""` | Comma-separated case-sensitive administrator subjects |
| config.oidc.autoLinkByEmail | bool | `false` | Link eligible local accounts by authoritative verified email |
| config.oidc.autoProvision | bool | `true` | Provision new OIDC users |
| config.oidc.clientId | string | `""` | OAuth client ID (maps to OPENLICENSD_OIDC_CLIENT_ID) |
| config.oidc.defaultRole | string | `"viewer"` | Default role for new SSO users (maps to OPENLICENSD_OIDC_DEFAULT_ROLE) |
| config.oidc.emailAuthority | string | `""` | Email authority (empty infers Google for the Google issuer) |
| config.oidc.enabled | bool | `false` | Enable OIDC SSO (maps to OPENLICENSD_OIDC_ENABLED) |
| config.oidc.identityPolicy | string | `"verified_email"` | Identity validation policy |
| config.oidc.issuerUrl | string | `""` | OIDC issuer URL (maps to OPENLICENSD_OIDC_ISSUER_URL) |
| config.oidc.legacyIssuer | string | `""` | One-time confirmed historical issuer for OIDC identity migration |
| config.oidc.providerName | string | `"SSO"` | SSO button label (maps to OPENLICENSD_OIDC_PROVIDER_NAME) |
| config.oidc.providerType | string | `"generic"` | Provider adapter: generic, google, or entra |
| config.oidc.providers | object | `{}` | Named providers (map keyed by provider ID); empty uses legacy configuration |
| config.oidc.redirectUrl | string | `""` | Callback URL registered with the IdP (maps to OPENLICENSD_OIDC_REDIRECT_URL) |
| config.oidc.roleMapping | object | `{}` | Trusted claim and value-to-role mapping |
| config.oidc.roleSync | string | `"on_create"` | Assign mapped roles only on account creation |
| config.oidc.scopes | string | `"openid,profile,email"` | Comma-separated scopes (maps to OPENLICENSD_OIDC_SCOPES) |
| config.oidc.sessionPolicy.revokeOnProviderDisable | bool | `false` | Revoke OIDC sessions whose issuer is intentionally disabled |
| config.oidc.tenantId | string | `""` | Tenant UUID for Entra |
| config.rateLimit.authenticatedBurst | int | `60` | Burst capacity for authenticated admin endpoints (maps to OPENLICENSD_RATE_LIMIT_AUTHENTICATED_BURST) |
| config.rateLimit.authenticatedPerMinute | int | `300` | Sustained request rate for authenticated admin endpoints (maps to OPENLICENSD_RATE_LIMIT_AUTHENTICATED_PER_MINUTE) |
| config.rateLimit.backend | string | `"memory"` | Rate limit backend: memory (per-replica) or postgres (shared across replicas) (maps to OPENLICENSD_RATE_LIMIT_BACKEND) |
| config.rateLimit.enabled | bool | `true` | Enable rate limiting on public, login, and authenticated endpoints (maps to OPENLICENSD_RATE_LIMIT_ENABLED) |
| config.rateLimit.failOpen | bool | `true` | When backend is postgres, allow requests on bucket store errors (maps to OPENLICENSD_RATE_LIMIT_FAIL_OPEN) |
| config.rateLimit.idleMinutes | int | `10` | Minutes before unused per-IP buckets are evicted (maps to OPENLICENSD_RATE_LIMIT_IDLE_MINUTES) |
| config.rateLimit.loginBurst | int | `10` | Burst capacity for login endpoints (maps to OPENLICENSD_RATE_LIMIT_LOGIN_BURST) |
| config.rateLimit.loginPerMinute | int | `30` | Sustained request rate for login and OIDC endpoints (maps to OPENLICENSD_RATE_LIMIT_LOGIN_PER_MINUTE) |
| config.rateLimit.publicBurst | int | `60` | Burst capacity for public endpoints (maps to OPENLICENSD_RATE_LIMIT_PUBLIC_BURST) |
| config.rateLimit.publicPerMinute | int | `600` | Sustained request rate for /validate and /registry-credentials (maps to OPENLICENSD_RATE_LIMIT_PUBLIC_PER_MINUTE) |
| config.requestBodyMaxBytes | int | `1048576` | Maximum HTTP request body size in bytes (maps to OPENLICENSD_REQUEST_BODY_MAX_BYTES) |
| config.requestTimeoutSeconds | int | `30` | Per-request context deadline in seconds; 0 disables (maps to OPENLICENSD_REQUEST_TIMEOUT_SECONDS) |
| config.sessionCleanupIntervalMinutes | int | `60` | Interval in minutes for deleting expired/revoked sessions; 0 disables (maps to OPENLICENSD_SESSION_CLEANUP_INTERVAL_MINUTES) |
| config.sessionMaxLifetimeHours | int | `168` | Absolute session lifetime in hours (maps to OPENLICENSD_SESSION_MAX_LIFETIME_HOURS) |
| config.sessionTTLHours | int | `24` | Session TTL in hours (maps to OPENLICENSD_SESSION_TTL_HOURS) |
| config.trustedProxies | string | `""` | Comma-separated trusted proxy IPs or CIDRs (maps to OPENLICENSD_TRUSTED_PROXIES) |
| extraArgs | list | `[]` | Extra command-line arguments passed to OpenLicensd |
| extraEnv | list | `[]` | Extra environment variables for the OpenLicensd container |
| fullnameOverride | string | `""` | Override the full release name used for all resources |
| image.pullPolicy | string | `"IfNotPresent"` | Image pull policy |
| image.repository | string | `"ghcr.io/alvarorg14/openlicensd"` | Container image repository |
| image.tag | string | `""` | Image tag. Defaults to the chart appVersion when empty |
| imagePullSecrets | list | `[]` | Secrets for pulling images from private registries |
| ingress.annotations | object | `{}` | Ingress annotations |
| ingress.className | string | `""` | Ingress class name |
| ingress.enabled | bool | `false` | Create an Ingress resource |
| ingress.hosts | list | `[{"host":"openlicensd.local","paths":[{"path":"/","pathType":"Prefix"}]}]` | Ingress host rules |
| ingress.tls | list | `[]` | Ingress TLS configuration |
| nameOverride | string | `""` | Override the chart name used in labels and resource names |
| networkPolicy.allowExternal | bool | `true` | Allow ingress from any source to the HTTP and metrics ports |
| networkPolicy.allowExternalEgress | bool | `true` | Allow egress to any destination (required for external PostgreSQL, OIDC, and Harbor) |
| networkPolicy.annotations | object | `{}` | Annotations to add to the NetworkPolicy |
| networkPolicy.enabled | bool | `false` | Create a NetworkPolicy for OpenLicensd pods |
| networkPolicy.extraEgress | list | `[]` | Additional egress rules appended to the policy |
| networkPolicy.extraIngress | list | `[]` | Additional ingress rules appended to the policy |
| nodeSelector | object | `{}` | Node labels for pod assignment |
| pdb.annotations | object | `{}` | Annotations to add to the PodDisruptionBudget |
| pdb.enabled | bool | `false` | Create a PodDisruptionBudget for OpenLicensd pods |
| pdb.maxUnavailable | int | `1` | Maximum pods that may be unavailable during voluntary disruptions. Used when minAvailable is empty. |
| pdb.minAvailable | string | `""` | Minimum pods that must remain available during voluntary disruptions. When set (including 0), takes precedence over maxUnavailable. Leave empty to use maxUnavailable instead. |
| podAnnotations | object | `{}` | Annotations to add to OpenLicensd pods |
| podLabels | object | `{}` | Labels to add to OpenLicensd pods |
| podSecurityContext | object | `{"fsGroup":65532,"runAsGroup":65532,"runAsNonRoot":true,"runAsUser":65532}` | Pod-level security context |
| replicaCount | int | `1` | Number of OpenLicensd replicas |
| resources | object | `{"limits":{"memory":"256Mi"},"requests":{"cpu":"50m","memory":"256Mi"}}` | CPU and memory resource requests and limits for the OpenLicensd container |
| secret.data | object | `{"bootstrapAdminPasswordHash":"","databasePassword":"","harborAdminPassword":"","harborAdminUsername":"","oidcClientSecret":"","oidcClientSecrets":{}}` | Secret data when mode is `create` |
| secret.data.bootstrapAdminPasswordHash | string | `""` | Bcrypt hash for bootstrap admin password (maps to OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH) |
| secret.data.databasePassword | string | `""` | PostgreSQL password (maps to OPENLICENSD_DATABASE_PASSWORD) |
| secret.data.harborAdminPassword | string | `""` | Harbor admin password (maps to OPENLICENSD_HARBOR_ADMIN_PASSWORD) |
| secret.data.harborAdminUsername | string | `""` | Harbor admin username (maps to OPENLICENSD_HARBOR_ADMIN_USERNAME) |
| secret.data.oidcClientSecret | string | `""` | OIDC client secret (maps to OPENLICENSD_OIDC_CLIENT_SECRET) |
| secret.data.oidcClientSecrets | object | `{}` | Named provider client secrets, keyed by provider ID |
| secret.existingSecret | string | `""` | Name of an existing Secret when mode is `existing` |
| secret.externalSecrets.refreshInterval | string | `"1h"` | How often the ExternalSecret refreshes the target Secret |
| secret.externalSecrets.remoteRefs | list | `[]` | Remote secret references. Each entry maps a Kubernetes Secret key to a remote property. Example: remoteRefs:   - secretKey: OPENLICENSD_DATABASE_PASSWORD     remoteRef:       key: openlicensd/database       property: password |
| secret.externalSecrets.secretStoreRef | object | `{"kind":"SecretStore","name":""}` | Reference to a SecretStore or ClusterSecretStore |
| secret.mode | string | `"create"` | Secret provisioning mode: `create`, `existing`, or `externalSecrets` |
| secret.name | string | `""` | Secret name when mode is `create` or `externalSecrets`. Defaults to `<release>-openlicensd-secret` |
| securityContext | object | `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true}` | Container-level security context |
| service.annotations | object | `{}` | Annotations to add to the Service |
| service.port | int | `8080` | Service port exposed for the API and UI |
| service.type | string | `"ClusterIP"` | Kubernetes Service type |
| serviceAccount.annotations | object | `{}` | Annotations to add to the ServiceAccount |
| serviceAccount.create | bool | `true` | Create a dedicated ServiceAccount for OpenLicensd |
| serviceAccount.name | string | `""` | ServiceAccount name. Generated from the release fullname when empty and create is true |
| serviceMonitor.annotations | object | `{}` | Annotations to add to the ServiceMonitor |
| serviceMonitor.enabled | bool | `false` | Create a Prometheus Operator ServiceMonitor for /metrics scraping |
| serviceMonitor.honorLabels | bool | `false` | Honor labels from the scraped metrics |
| serviceMonitor.interval | string | `"30s"` | Scrape interval |
| serviceMonitor.labels | object | `{}` | Extra labels for Prometheus Operator serviceMonitorSelector matching |
| serviceMonitor.metricRelabelings | list | `[]` | Relabeling rules applied to scraped metrics |
| serviceMonitor.relabelings | list | `[]` | Relabeling rules applied before ingestion |
| serviceMonitor.scrapeTimeout | string | `""` | Scrape timeout. Leave empty to omit. |
| strategy.rollingUpdate.maxSurge | string | `"25%"` | Maximum surge during a rolling update |
| strategy.rollingUpdate.maxUnavailable | string | `"25%"` | Maximum unavailable replicas during a rolling update |
| strategy.type | string | `"RollingUpdate"` | Deployment update strategy; use Recreate for controlled historical OIDC upgrades |
| tolerations | list | `[]` | Tolerations for pod assignment |
| topologySpreadConstraints | list | `[]` | Topology spread constraints for pod assignment |

----------------------------------------------
Autogenerated from chart metadata using [helm-docs v1.14.2](https://github.com/norwoodj/helm-docs/releases/v1.14.2)

Named OIDC providers use `config.oidc.providers` and, with `secret.mode: create`, `secret.data.oidcClientSecrets`. Existing Secret and ExternalSecret modes must supply `OPENLICENSD_OIDC_<UPPERCASE_ID>_CLIENT_SECRET` for each enabled provider. See [OIDC SSO](../../docs/oidc-sso.md#multiple-providers) and [the CI example](ci/oidc-providers-values.yaml). Legacy single-provider values remain supported when the provider map is empty. Provider IDs `default`, `login`, `callback`, and `provider` are reserved. Issuer and redirect URLs require HTTPS except on loopback; configure the exact provider callback path and include `openid` in scopes.

For setup and lifecycle guidance see [Google](../../docs/oidc/google.md), [Microsoft Entra](../../docs/oidc/microsoft-entra-id.md), [multiple providers](../../docs/oidc/multiple-providers.md), [session security](../../docs/oidc/security.md#sessions-and-revocation), and the [historical migration guide](../../docs/oidc/migration.md). Coordinate provider configuration across replicas before enabling the opt-in provider-disable session policy.

Each named provider (or the legacy `config.oidc`) accepts `roleSync: on_create`, `roleMapping: {claim: roles, mappings: {OpenLicensd.Admin: admin}}`, and an optional `accessPolicy: {claim: roles, allowedValues: [OpenLicensd.Admin]}`. See [role mapping and access policy](../../docs/oidc-sso.md#role-mapping-and-access-policy) for trust, precedence, and session behavior.
