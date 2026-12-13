# Migrate existing OIDC identities

This guide concerns historical database identities. Changing identity providers is a separate [transition](provider-transition.md). Before any upgrade, take and verify a PostgreSQL backup, record the old image, authentication settings, user UUIDs, roles and resources, and test administrator recovery. Migrations are forward-only; rollback requires a pre-upgrade backup and can discard subsequent writes. The full deployment-specific procedure is in the [upgrade runbook](../upgrade.md#historical-oidc-identity-upgrade-migration-016).

## Choose your scenario

- **Fresh or local-only installation:** no historical OIDC identities exist, so no historical issuer is needed.
- **Existing Google OIDC:** independently confirm Google was the issuer, then set `OPENLICENSD_OIDC_LEGACY_ISSUER=https://accounts.google.com` or Helm `config.oidc.legacyIssuer: https://accounts.google.com`. Preserve the existing Google OAuth client registration during the initial migration.
- **Existing generic OIDC:** obtain the exact historical issuer from the old deployment, for example `https://identity.example.com/realms/company`. Generic verified email is not automatically an authority for new email-based administrator selection or linking; configure an authority only when justified. Existing users retain their roles.
- **Move directly to named providers:** the global legacy issuer remains valid alongside named configuration. Move client secrets to named Secret keys, register new named callback URLs, remove legacy provider variables, and verify identities. When practical, complete historical migration before enabling additional providers. The [Secret transition](../upgrade.md#helm-secret-transition-to-named-providers) lists exact keys.
- **Issuer unknown:** inspect protected deployment records or the old provider configuration. The server cannot safely infer ownership from a new issuer; local recovery remains possible when configured. Never mark migration complete merely to bypass this check.
- **Multiple historical issuers:** the automatic backfill accepts one confirmed issuer. Do not assign all subjects to one issuer with a blanket SQL update. Arrange independently verified, per-identity administrator-assisted repair with a backup.

## Controlled upgrade

1. Confirm the exact historical issuer and set the temporary global setting. Stop **all** old application writers and prevent restarts; leave PostgreSQL running. For Kubernetes, suspend HPA and GitOps reconciliation, scale old workloads down, and use `strategy.type: Recreate` for the new Deployment. Recreate does not stop independent workloads. This transition requires downtime.
2. Start the new version and inspect startup logs for `legacy oidc identity migration completed`. If the issuer is missing or backfill fails, OIDC is disabled and local recovery is available only when a usable local login exists. If no usable local login exists, startup fails. `/readyz` checks PostgreSQL, not OIDC recovery.
3. Run these read-only checks:

```sql
SELECT completed FROM legacy_oidc_migration;
SELECT COUNT(*) AS pending_identities FROM legacy_oidc_identities_pending;
SELECT issuer, COUNT(*) AS identities FROM user_identities GROUP BY issuer ORDER BY issuer;
```

Expect `completed = true`, zero pending rows, and the expected count under the confirmed issuer. Verify existing administrator and ordinary logins, UUIDs, roles, licenses, and other resources. Remove the temporary setting, restart, and verify again before restoring normal scaling and reconciliation.

Migration 021 revokes historical OIDC sessions without an attributable identity; some older password sessions may also have been labeled OIDC and will be signed out. Migration 022 limits existing sessions to seven days from their creation, potentially expiring older sessions immediately. Interrupted authentication flows must restart. Identity records already deleted before upgrade cannot be reconstructed automatically. If verification fails, investigate logs and repair the actual issue; restore a pre-upgrade backup to return to the previous binary, accounting for writes lost since that backup. See [troubleshooting](troubleshooting.md).
