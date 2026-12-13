# Upgrading OpenLicensd

OpenLicensd applies PostgreSQL schema migrations automatically on startup. There is no down-migration path — once a migration commits, the only way to undo a schema change is to restore a pre-upgrade database backup and run the previous binary or image.

This runbook covers upgrade steps for Helm, Docker Compose, single-container, and binary deployments, how migrations behave during rolling updates, and how to roll back when something goes wrong.

> **Warning:** OpenLicensd does not publish an upgrade SLA. The guidance below helps operators plan upgrades; it is not a product guarantee.

## Identity lifecycle and session security

Before upgrading, back up PostgreSQL and verify a recovery administrator can sign in. Migration 021 revokes historical OIDC sessions that cannot be attributed to an identity; affected users must sign in again. Older releases labeled some password sessions with the user’s OIDC provider, so those sessions may also be revoked conservatively. Migration 022 sets a seven-day absolute expiry based on creation time for existing sessions and clamps their inactivity expiry, so older sessions may expire immediately. New sessions use the configured absolute limit. Identity records already deleted before this upgrade cannot be reconstructed automatically. Migration 023 adds lookup indexes for administrator-only related-account signals without altering account ownership.

Avoid running old and new binaries concurrently during migration: older versions do not enforce identity reservations or the new session guarantees. Test rollback using a backup; restoring it loses subsequent changes. See [OIDC SSO](oidc-sso.md) for identity release, fresh authentication, provider disablement and coordinated rollout guidance.

## What this covers

| Deployment | Upgrade method |
|------------|----------------|
| **Helm / Kubernetes** | `helm upgrade` with a pinned chart version; rolling pod replacement |
| **Docker Compose stack** (`make stack-up`) | Pull a pinned image tag and recreate the app container |
| **Single container** | Stop, replace the image, restart with the same database connection env vars |
| **Binary** | Replace the executable and restart the process |

For HA, replica-count, and rate-limiting caveats during multi-replica deployments, see [scaling.md](scaling.md).

When `v1.0.0` is published, the `0.x` release line is end-of-life — plan to upgrade before that date. See [SECURITY.md](../SECURITY.md#supported-versions) and [SUPPORT.md](../SUPPORT.md#supported-versions).

## Historical OIDC identity upgrade (migration 016)

For scenario selection, provider transitions, and recovery, see the dedicated [OIDC migration guide](oidc/migration.md).

When upgrading from a version that stored OIDC subjects in `users.external_id`, old and new authentication writers **must not run concurrently**. Migration 016 takes a one-time snapshot; old replicas can still write legacy identities after that snapshot. An additive schema and a rolling deployment do not make those writes safe. There is no zero-downtime historical migration guarantee.

1. Record the source version, image or binary, authentication configuration, user UUIDs, roles and associated resources. Take and verify a PostgreSQL backup as described in [backup and restore](backup-restore.md). Verify local administrator login and recovery credentials where available.
2. Independently confirm the **exact historical issuer** from the old IdP configuration. Set `OPENLICENSD_OIDC_LEGACY_ISSUER` to that HTTPS issuer (Helm: `config.oidc.legacyIssuer`). This global temporary setting is independent of the current provider and works with OIDC disabled. Do not infer it from the new provider. If historical accounts came from multiple issuers, automatic migration cannot determine ownership: arrange administrator-assisted, independently verified migration before proceeding.
3. Stop every old OpenLicensd process and prevent controllers from restarting it. Keep PostgreSQL running. Confirm old pods or processes have exited before starting the new version. See the deployment-specific steps below.
4. Start the new version, allow schema migration and backfill to complete, and inspect startup logs. On backfill failure, the structured error reports `reason` and, when available, `pending_identities`; `legacy_issuer_required` means the confirmed issuer must be supplied, while `migration_failed` requires investigating the accompanying error. Configured OIDC is disabled; local recovery remains available only if a usable local login exists. A usable local login does not guarantee administrator access or that its password is known. If no usable local login exists, startup fails. `/readyz` checks database availability, not OIDC or administrator recovery.
5. Run the read-only SQL below. Verify existing administrator and ordinary users can authenticate, and that their UUIDs, roles, licenses and other resources are unchanged. Remove the temporary issuer, restart or redeploy, and verify authentication again. Restore normal update strategy, autoscaling and reconciliation.

```sql
SELECT completed FROM legacy_oidc_migration;
SELECT COUNT(*) AS pending_identities FROM legacy_oidc_identities_pending;
SELECT issuer, COUNT(*) AS identities FROM user_identities GROUP BY issuer ORDER BY issuer;
```

Expect `completed = true`, zero pending rows, and the expected count under the confirmed historical issuer. These tables do not exist on older versions before migration 016. Do not modify the completion marker to bypass a failure. Resolve the cause and retry; backfill and completion are transactional. Restore the pre-upgrade backup before running the old version again after a committed migration; this also discards subsequent database writes.

### Stopping writers by deployment

- **Helm / Kubernetes:** suspend the HPA and other controllers that scale or recreate the old workload, then scale it to zero and wait for all old pods to terminate. Deploy the new version with `strategy.type=Recreate` and `config.oidc.legacyIssuer` set. `Recreate` causes downtime; it does not stop independent workloads or controllers. Verify all writers have stopped before deploying. Restore the previous strategy and HPA after verification.
- **GitOps:** suspend reconciliation and automated image updates first, disable the HPA in the source of truth, and stop the old workload. Commit the new image, temporary issuer and `Recreate` strategy to the desired configuration; resume reconciliation only after old writers have stopped. Remove the temporary setting and restore scaling and strategy in Git after verification, so reconciliation does not undo the procedure.
- **Docker Compose:** stop the application service with `docker compose -f docker-compose.stack.yml stop openlicensd`, ensure it cannot restart, configure the issuer in `oidc.env`, then recreate the service using the pinned new image. Do not stop or remove the database volume.
- **Standalone Docker:** stop and remove the old application container, ensure its restart policy or supervisor cannot recreate it, then start the pinned new image with the issuer in a protected environment file.
- **Binary:** stop the service and disable its supervisor's automatic restart, verify all old processes have exited, then install and start the new binary with the issuer configured. Restore supervision after verification.

### Helm Secret transition to named providers

Supply all named provider credentials before enabling them. In `secret.mode=create`, move `secret.data.oidcClientSecret` to `secret.data.oidcClientSecrets.<provider-id>` and remove the legacy value. In `existing` mode, replace `OPENLICENSD_OIDC_CLIENT_SECRET` in the referenced Secret with each `OPENLICENSD_OIDC_<UPPERCASE_ID>_CLIENT_SECRET`. In `externalSecrets` mode, update `secret.externalSecrets.remoteRefs` and the remote secret references to produce those named keys, removing the old key. Verify the resulting Secret contains the intended keys without printing secret values. Restart the workload after externally managed Secret changes; they do not automatically trigger the chart checksum rollout. Avoid `helm upgrade --reuse-values` when it would retain obsolete legacy values or keys; use a reviewed complete values file and inspect the rendered resources. Nonempty mixed legacy and named settings are intentionally rejected.

## Offline recovery audit migration (020)

Migration `020_operator_audit.sql` permits `operator` audit actors for explicit offline administrator recovery. It is forward-only. Restore a pre-upgrade backup before rolling back to a version that cannot represent these audit events; the restore loses writes after the backup. See [administrator recovery](oidc-sso.md#administrator-bootstrap-and-recovery).

## Upgrading to v0.9.0 — discrete database configuration

OpenLicensd v0.9.0 removes `OPENLICENSD_DATABASE_URL`. Configure PostgreSQL with discrete variables instead:

| Removed | Replacement |
|---------|-------------|
| `OPENLICENSD_DATABASE_URL=postgres://user:pass@host:5432/db?sslmode=require` | `OPENLICENSD_DATABASE_HOST=host`, `OPENLICENSD_DATABASE_PORT=5432`, `OPENLICENSD_DATABASE_USER=user`, `OPENLICENSD_DATABASE_PASSWORD=pass`, `OPENLICENSD_DATABASE_NAME=db`, `OPENLICENSD_DATABASE_SSLMODE=require` |
| Helm `secret.data.databaseUrl` | `config.database.host` / `port` / `name` / `user` / `sslmode` / `options` plus `secret.data.databasePassword` |

Before upgrading to v0.9.0:

1. Map your existing URL into the discrete variables (or Helm values) using the table above.
2. For local development, update `.env` from [`.env.example`](../.env.example).
3. For Helm, update values and run `helm upgrade` with the new `config.database.*` keys — see [configuration.md](configuration.md).

Go integration tests use `OPENLICENSD_TEST_DATABASE_URL` (URL format) — this variable is **not** read by the server binary.

## Before you upgrade

1. **Read the release notes** — open the [GitHub release](https://github.com/alvarorg14/openlicensd/releases) for the target version, or the in-repo [CHANGELOG.md](../CHANGELOG.md). Check the **Breaking Changes** section first. Pull requests labeled `breaking-change` land there and may require config, API client, or operational changes before you deploy.
2. **Pin a version** — do not rely on floating tags in production:
   - Helm: `--version X.Y.Z` (OCI chart from `oci://ghcr.io/alvarorg14/charts/openlicensd`)
   - Docker image: `ghcr.io/alvarorg14/openlicensd:X.Y.Z` (not `latest`)
   - Docker Compose stack: `OPENLICENSD_IMAGE_TAG=X.Y.Z make stack-up`
3. **Take a backup** — always run `pg_dump` immediately before upgrading. See [backup-restore.md](backup-restore.md) for commands and format. This is your rollback path if a migration commits and you need to revert.
4. **Confirm current health** — `GET /readyz` should return `200` before you start. A database that is already unreachable will block the new version from starting too.

## How migrations work

Migrations live in `server/internal/store/migrations/` as numbered SQL files (for example `009_rate_limit_buckets.sql`). They are embedded in the binary and applied automatically when the server connects to PostgreSQL.

| Behavior | Detail |
|----------|--------|
| **Forward-only** | There are no down-migration files. Applied migrations are recorded in `schema_migrations` and never re-run. |
| **Ordering** | Files are sorted by filename and applied in sequence. |
| **Transactions** | Each file runs inside a single transaction. On SQL error, that file rolls back and startup aborts. |
| **Concurrency** | Multiple replicas starting at once serialize on a PostgreSQL advisory lock (`pg_advisory_lock`). Only one process applies pending migrations at a time. |
| **Readiness** | `store.Migrate` runs before the HTTP server listens. `/readyz` returns `503` until migrations finish and the database ping succeeds. |
| **Logging** | At `info` level, look for `migration applied` (per file), `migrations complete` (batch), or `schema up to date` (nothing pending), followed by `database connected`. |

Example of a destructive forward step: migration `008_drop_archived_at.sql` drops columns with no automatic undo.

The Helm chart maps the Kubernetes **startup** probe to `/readyz` (5 s period, 30 failure threshold ≈ 150 s) so new pods stay unready until migrations complete. Old pods normally continue serving until the new pod passes readiness. The historical OIDC upgrade above is an exception and requires a controlled stop.

## Upgrade steps

### Helm (Kubernetes)

Replace `X.Y.Z` with the target release version:

```bash
helm upgrade openlicensd oci://ghcr.io/alvarorg14/charts/openlicensd \
  --version X.Y.Z \
  --namespace openlicensd \
  --reuse-values
```

Wait for the rollout:

```bash
kubectl rollout status deployment/openlicensd -n openlicensd
kubectl get pods -n openlicensd -l app.kubernetes.io/name=openlicensd
```

Verify:

```bash
kubectl port-forward -n openlicensd svc/openlicensd 8080:8080
curl -s -o /dev/null -w "%{http_code}\n" localhost:8080/readyz
# Expect 200
```

Sign in to the admin UI and spot-check licenses, products, and policies.

`--reuse-values` keeps your existing ConfigMap and Secret settings. To change configuration at the same time, pass `-f my-values.yaml` or `--set` flags alongside `--reuse-values` as needed.

### Docker Compose stack

Pin the image tag and recreate the app container (Postgres data is preserved in the `postgres_data` volume):

```bash
OPENLICENSD_IMAGE_TAG=X.Y.Z make stack-up
```

Verify:

```bash
curl -s -o /dev/null -w "%{http_code}\n" localhost:8080/readyz
```

### Single container

```bash
docker stop openlicensd
docker pull ghcr.io/alvarorg14/openlicensd:X.Y.Z
docker rm openlicensd
docker run -d \
  --name openlicensd \
  -p 8080:8080 \
  -e OPENLICENSD_DATABASE_HOST=host \
  -e OPENLICENSD_DATABASE_PORT=5432 \
  -e OPENLICENSD_DATABASE_USER=user \
  -e OPENLICENSD_DATABASE_PASSWORD=pass \
  -e OPENLICENSD_DATABASE_NAME=openlicensd \
  -e OPENLICENSD_DATABASE_SSLMODE=require \
  # ... same env vars as before ...
  ghcr.io/alvarorg14/openlicensd:X.Y.Z
```

Use the same environment variables (especially the discrete `OPENLICENSD_DATABASE_*` settings) as the previous container.

### Binary

```bash
# Stop the running process (systemd, supervisor, etc.)
cp bin/openlicensd bin/openlicensd.bak
# Replace bin/openlicensd with the new release binary
./bin/openlicensd
```

Or build from source at the release tag:

```bash
git fetch --tags
git checkout vX.Y.Z
make build
```

## Mixed-version rolling updates

During a Kubernetes rolling update, old and new pods may run simultaneously:

1. A new pod acquires the advisory lock and applies pending migrations.
2. Once a migration commits, **all** pods — including ones still running the old binary — query the new schema.
3. **Additive** migrations (new tables, new nullable columns) are usually safe across mixed versions.
4. **Destructive** migrations (DROP, RENAME, NOT NULL on existing rows) can break old replicas until they are replaced.

For releases with destructive schema changes noted in the release notes:

- Scale to a single replica before upgrading, **or**
- Accept a brief window where old pods may error until the rollout completes.

After the rollout, confirm all pods are on the new image and `/readyz` is `200` on each endpoint you expose.

## Rollback

Rollback strategy depends on whether migrations committed.

### New version never became ready

If the new pod or process failed during migration (startup probe timeout, crash loop, SQL error in logs) and **no** `migration applied` line appeared for the target version:

1. Redeploy the previous chart version, image tag, or binary.
2. No database restore is required — the failed migration rolled back inside its transaction.

Helm example:

```bash
helm rollback openlicensd -n openlicensd
```

### Migrations committed

If `schema_migrations` contains versions from the new release, **redeploying the old binary alone is not enough**. The old binary expects the old schema.

1. **Stop OpenLicensd** (scale Deployment to 0, or stop the container/binary).
2. **Restore the pre-upgrade dump** — follow [backup-restore.md](backup-restore.md). Use the `pg_dump` you took immediately before upgrading.
3. **Start the previous version** (pinned image tag or binary matching the restored schema).

> **Warning:** Restoring a dump replaces all database state as of backup time. License validations, admin sessions, and other changes made after the dump are lost.

`helm rollback` without a database restore only helps when the new release never applied migrations.

## Breaking changes

OpenLicensd uses GitHub labels and Release Drafter to surface breaking changes:

| Signal | Meaning |
|--------|---------|
| PR label `breaking-change` | Included in the release notes **Breaking Changes** section; Release Drafter bumps the major version component |
| PR label `deprecations` | Included in the **Deprecations** section |
| [docs/openapi.yaml](openapi.yaml) | HTTP API contract (stamped at publish time on releases) |

From **v1.0.0** onward, the formal API stability and deprecation policy is [COMPATIBILITY.md](../COMPATIBILITY.md). Pre-1.0 releases did not follow that contract — see the [Pre-1.0 history](../COMPATIBILITY.md#pre-10-history) section when upgrading from 0.x.

When a release lists breaking changes, read each item and verify:

- New or renamed environment variables ([configuration.md](configuration.md))
- HTTP API request/response changes ([api.md](api.md), [openapi.yaml](openapi.yaml))
- Database schema changes that affect mixed-version rollouts (see above)
- Helm values changes ([charts/openlicensd/README.md](../charts/openlicensd/README.md))

## What not to do

- Do not skip the pre-upgrade `pg_dump` — it is the only supported rollback path after migrations commit.
- Do not edit migration files that have already been applied in any environment. Add a new numbered file instead (see [CONTRIBUTING.md](../CONTRIBUTING.md)).
- Do not run a newer OpenLicensd binary against a database restored from a dump taken while a **newer** version was running, then downgrade the binary without restoring — `schema_migrations` and the schema must match the binary.
- Do not leave old replicas serving after a destructive migration if the release notes warn about schema incompatibility.
- Do not use `make dev-db-reset` or `make stack-down ARGS=-v` when you intend to keep data — both drop the Postgres volume.

## Related

- [production-checklist.md](production-checklist.md) — upgrade and go-live checklists
- [scaling.md](scaling.md) — HA, scaling, and multi-replica caveats
- [backup-restore.md](backup-restore.md) — `pg_dump`/`pg_restore` and RPO/RTO guidance
- [deployment.md](deployment.md) — Helm, Docker, binary install, and health probes
- [troubleshooting.md](troubleshooting.md) — common failures: database, migrations, OIDC, Harbor
- [configuration.md](configuration.md) — environment variables and Helm values
- [architecture.md](architecture.md) — components and data model
- [QUICKSTART.md](../QUICKSTART.md) — get running quickly
- [charts/openlicensd/README.md](../charts/openlicensd/README.md) — Helm chart reference
