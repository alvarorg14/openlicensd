# Prometheus metrics

OpenLicensd exposes a Prometheus scrape endpoint on a **dedicated HTTP listener** separate from the API/UI server. This keeps `/metrics` off the Ingress and away from public traffic.

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `OPENLICENSD_METRICS_ENABLED` | `true` | Enable the metrics listener |
| `OPENLICENSD_METRICS_ADDR` | `:9090` | Listen address for `/metrics` (must differ from `OPENLICENSD_ADDR`) |

When enabled, the process listens on `OPENLICENSD_METRICS_ADDR` and serves `GET /metrics` in Prometheus text format.

## Scrape configuration

Example Prometheus scrape config (adjust host/port for your deployment):

```yaml
scrape_configs:
  - job_name: openlicensd
    static_configs:
      - targets: ["openlicensd:9090"]
    metrics_path: /metrics
```

In Kubernetes, scrape the `metrics` Service port (see the Helm chart). Enable the optional ServiceMonitor when Prometheus Operator is installed:

```yaml
serviceMonitor:
  enabled: true
  labels:
    release: kube-prometheus-stack
```

Set `serviceMonitor.labels` to match your Prometheus `serviceMonitorSelector` when required.

## Exported metrics

All application metrics use the `openlicensd_` prefix.

### HTTP

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `openlicensd_http_requests_total` | Counter | `method`, `route`, `status` | API requests by chi route pattern (not raw URL path) |
| `openlicensd_http_request_duration_seconds` | Histogram | `method`, `route` | Request latency; `route="/api/v1/validate"` covers validation latency |

Unmatched routes (static SPA assets, 404s) are labeled `route="other"`.

### OIDC

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `openlicensd_oidc_flows_started_total` | Counter | `provider`, `purpose` | Browser flows started; purpose is `login`, `link`, or `reauth` |
| `openlicensd_oidc_callbacks_total` | Counter | `provider`, `outcome` | Callback outcome: `login` issued a session, `link` reached same-origin confirmation, `reauth` verified fresh authentication, or `failure` |
| `openlicensd_oidc_callback_duration_seconds` | Histogram | `provider` | Server processing time for callbacks, including token exchange |

Provider labels are configured provider IDs, never request-supplied unknown IDs. A `link` callback is not a completed identity link; the subsequent confirmation can still fail. These metrics do not label users, claims, sessions, or token values. Successful identity changes are recorded in the audit log.

### License validation

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `openlicensd_license_validations_total` | Counter | `result`, `reason` | Validation outcomes from `/validate` and `/registry-credentials` |

`result` is `valid` or `invalid`. `reason` is one of: `ok`, `not_found`, `expired`, `revoked`, `product_mismatch`, `fingerprint_required`, `activation_limit`, or `unknown`.

### Rate limiting

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `openlicensd_rate_limit_errors_total` | Counter | `scope` | Postgres backend failures during rate limit checks (`public`, `login`, or `authenticated`) |

### Database pool

| Metric | Type | Description |
|--------|------|-------------|
| `openlicensd_db_pool_acquired_connections` | Gauge | Currently acquired connections |
| `openlicensd_db_pool_idle_connections` | Gauge | Idle connections |
| `openlicensd_db_pool_total_connections` | Gauge | Total connections in the pool |
| `openlicensd_db_pool_max_connections` | Gauge | Configured pool maximum |
| `openlicensd_db_pool_acquire_count_total` | Counter | Successful acquires |
| `openlicensd_db_pool_empty_acquire_count_total` | Counter | Acquires that waited on an empty pool |
| `openlicensd_db_pool_canceled_acquire_count_total` | Counter | Acquires canceled by context |
| `openlicensd_db_pool_new_connections_count_total` | Counter | New connections opened |

Pool tuning is configured via `OPENLICENSD_DATABASE_*` env vars — see [configuration.md](configuration.md#database-pool).

### Build and runtime

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `openlicensd_build_info` | Gauge | `version` | Always `1`; version label carries the server build |

Standard Go runtime and process metrics from `client_golang` collectors are also included (`go_*`, `process_*`).

## Disabling metrics

Set `OPENLICENSD_METRICS_ENABLED=false` to disable the listener and all application metric registration.
