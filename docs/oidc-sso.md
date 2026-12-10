# OIDC Single Sign-On (SSO)

OpenLicensd supports generic OpenID Connect (OIDC) SSO alongside local email/password login. OIDC handles **authentication** (who you are); **authorization** (what you can do) stays in OpenLicensd — roles are assigned locally and are not synced from your identity provider.

## How it works

```mermaid
sequenceDiagram
    participant Browser
    participant API as OpenLicensd
    participant IdP as Identity Provider

    Browser->>API: GET /api/v1/auth/oidc/login
    API-->>Browser: 302 to IdP + browser binding cookie; encrypted transaction in PostgreSQL
    Browser->>IdP: Authorize
    IdP-->>Browser: 302 back with authorization code
    Browser->>API: GET /api/v1/auth/oidc/callback
    API->>IdP: Exchange code, verify ID token
    API->>API: Find or create user, issue session
    API-->>Browser: Session cookies + redirect to app
    Browser->>API: GET /api/v1/auth/me
```

1. The user clicks **Sign in with SSO** on the login page (or navigates to `/api/v1/auth/oidc/login`).
2. OpenLicensd stores an encrypted, short-lived, browser-bound transaction and redirects to your OIDC provider with PKCE, `state`, and `nonce`.
3. After the user authenticates, the provider redirects back to `/api/v1/auth/oidc/callback`.
4. OpenLicensd exchanges the code, verifies the ID token, resolves or provisions the user, and sets the same session cookies used by local login (`openlicensd_session` + `openlicensd_csrf`).
5. The admin UI works identically regardless of how the user signed in.

## Redirect URI (most common misconfiguration)

Register this **exact** redirect URI in your identity provider:

```text
https://<your-host>/api/v1/auth/oidc/callback
```

It must match `OPENLICENSD_OIDC_REDIRECT_URL` byte for byte — including scheme (`https`), host, port, path, and trailing slash (or lack thereof).

Examples:

| Deployment | Redirect URI |
|------------|--------------|
| Local dev | `http://localhost:8080/api/v1/auth/oidc/callback` |
| Production | `https://licenses.example.com/api/v1/auth/oidc/callback` |

## Configuration reference

| Variable | Default | Required when OIDC enabled | Description |
|----------|---------|--------------------------|-------------|
| `OPENLICENSD_OIDC_ENABLED` | `false` | — | Enable OIDC SSO |
| `OPENLICENSD_OIDC_ISSUER_URL` | — | Yes | OIDC issuer URL (discovery endpoint base) |
| `OPENLICENSD_OIDC_CLIENT_ID` | — | Yes | OAuth 2.0 client ID |
| `OPENLICENSD_OIDC_CLIENT_SECRET` | — | Yes | OAuth 2.0 client secret |
| `OPENLICENSD_OIDC_REDIRECT_URL` | — | Yes | Callback URL registered with the IdP |
| `OPENLICENSD_OIDC_SCOPES` | `openid,profile,email` | No | Comma-separated scopes |
| `OPENLICENSD_OIDC_DEFAULT_ROLE` | `viewer` | No | Role for newly provisioned users (`admin`, `operator`, or `viewer`) |
| `OPENLICENSD_OIDC_PROVIDER_NAME` | `SSO` | No | Button label on the login page |
| `OPENLICENSD_OIDC_ADMIN_EMAILS` | — | No | Authoritative verified emails that receive `admin` on **first** SSO login |
| `OPENLICENSD_LOCAL_LOGIN_ENABLED` | `true` | No | Allow email/password login (`false` for SSO-only) |

At least one of `OPENLICENSD_OIDC_ENABLED` or `OPENLICENSD_LOCAL_LOGIN_ENABLED` must be true.

### Minimal example

```bash
OPENLICENSD_OIDC_ENABLED=true
OPENLICENSD_OIDC_ISSUER_URL=https://accounts.google.com
OPENLICENSD_OIDC_CLIENT_ID=your-client-id.apps.googleusercontent.com
OPENLICENSD_OIDC_CLIENT_SECRET=your-client-secret
OPENLICENSD_OIDC_REDIRECT_URL=https://licenses.example.com/api/v1/auth/oidc/callback
OPENLICENSD_OIDC_DEFAULT_ROLE=viewer
OPENLICENSD_OIDC_PROVIDER_NAME=Google
OPENLICENSD_OIDC_ADMIN_EMAILS=admin@example.com
```

## Administrator bootstrap and recovery

On an empty database with local login enabled, set a valid `OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL` and bcrypt `OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH`. Startup creates one local administrator and ignores the bootstrap values once any user exists. Keep a working local administrator where possible.

For an SSO-only fresh installation set `OPENLICENSD_LOCAL_LOGIN_ENABLED=false`, enable OIDC and leave automatic provisioning enabled. Configure at least one explicit initial administrator selector on an enabled provider:

- Google: a case-sensitive `OPENLICENSD_OIDC_ADMIN_SUBJECTS`, or `OPENLICENSD_OIDC_ADMIN_EMAILS` with Google email authority. Gmail addresses and Workspace addresses backed by the actual `hd` claim can be authoritative; a Google account using a third-party email is not automatically authoritative.
- Microsoft Entra: the immutable `OPENLICENSD_OIDC_ADMIN_OBJECT_IDS` or case-sensitive OIDC `OPENLICENSD_OIDC_ADMIN_SUBJECTS`. Entra email is not an administrator selector.
- Generic OIDC: an immutable subject, or an email only when the operator explicitly trusts `OPENLICENSD_OIDC_EMAIL_AUTHORITY=provider_verified`. That choice authorizes this provider's verified email assertions for linking and initial admin assignment; make it only when justified.
- A trusted `roles` or `groups` claim mapping to `admin`, for example `OPENLICENSD_OIDC_ROLE_MAPPING_CLAIM=roles` and `OPENLICENSD_OIDC_ROLE_MAPPING='{"LicenseAdmin":"admin"}'`.

For named providers insert the uppercased provider ID before each provider setting. A configured selector is only a potential path: the IdP, account and access policy must actually allow a matching user. Role mappings and selectors apply only when an account is created; startup and subsequent logins never promote existing users. Avoid `defaultRole=admin`: it grants every newly provisioned user administrator access and is not an explicit bootstrap selector.

If no administrator can sign in, an operator with runtime and database access can explicitly create a **new** local recovery administrator. This command never modifies an existing account or resets its password. Provide the password through a protected pipe or mounted secret, not a process argument or shell history:

```bash
cat /run/secrets/openlicensd-recovery-password | openlicensd admin recover \
  --email recovery-admin@example.com --password-stdin
```

The password must be a single line of 8–72 bytes. The command reads the normal `OPENLICENSD_DATABASE_*` settings independently of OIDC settings, applies pending database migrations (follow the [controlled-stop upgrade procedure](upgrade.md#historical-oidc-identity-upgrade-migration-016) when upgrading an old installation), and writes an `admin.recover` audit event in the same transaction as account creation. Run it in an appropriately secured one-shot job or container with the same database configuration; the published image is distroless and does not contain a shell. With a running Kubernetes pod and a protected local secret file, `kubectl exec -i deploy/openlicensd -- /openlicensd admin recover --email recovery-admin@example.com --password-stdin < /secure/recovery-password` is one option. If no pod is running, use an operator-controlled one-shot Job with equivalent ConfigMap and Secret references.

Enable local login in the application configuration, redeploy, and sign in as the recovery account. Restore a durable administrator method, then disable or delete the recovery account and remove its temporary secret. Configuration changes require appropriate deployment access and may restart services. Last-administrator checks consider enabled local credentials and identities for configured providers, but cannot prove that a password is known, an IdP is reachable, or its policy will admit the administrator. The offline recovery mechanism remains necessary for those cases.

### URL and scope validation

Recognized Microsoft Entra issuer hosts require the `entra` adapter and a matching tenant UUID; selecting `generic` cannot bypass the tenant and email trust rules. Google issuer configurations cannot use the broader `provider_verified` authority. Administrator emails require an authoritative email policy; invalid or duplicate selectors are rejected.

Issuer and redirect URLs must be absolute HTTPS URLs with a host and without credentials, queries or fragments. HTTP is allowed only for `localhost` and loopback IP addresses in local development. The redirect path must be exactly `/api/v1/auth/oidc/callback` for legacy configuration or `/api/v1/auth/oidc/<provider>/callback` for a named provider; encoded paths are rejected. Use the actual external application origin and register the exact URI at the IdP. Issuer strings, paths and trailing slashes are not normalized. Private enterprise HTTPS issuers are supported.

Scopes are comma-separated; `openid` is required. Empty entries, duplicates and invalid scope syntax are rejected. `profile` and `email` are optional claims scopes, though the verified-email identity policy requires a verified email claim. Normal Entra login does not require Microsoft Graph permissions, `offline_access`, or stored refresh tokens. Invalid or unreachable provider discovery currently fails application startup rather than advertising a partially initialized provider; ensure a working local recovery path and investigate IdP connectivity before retrying.

## User provisioning and roles

The default `verified_email` policy requires a verified email. The opt-in `trusted_issuer` policy accepts a missing verification claim only for a tenant-specific Entra provider; an explicitly false, null or malformed verification claim is rejected.

After verification, OpenLicensd looks up the validated `(issuer, subject)` identity. If it does not exist, a new account is created with the configured default role. An existing account with the same email is a conflict unless the operator explicitly enables automatic linking for an authoritative verified email and the account is an enabled local account without another identity. Entra email is never authoritative for this purpose.

**Roles are managed locally.** On account creation, `OPENLICENSD_OIDC_ADMIN_EMAILS` grants admin only for authoritative addresses according to the configured email authority. Existing roles are not changed on login. A provider-verified email alone does not establish authority for linking or administrative privileges. `provider_verified` is an explicit operator declaration that the provider authoritatively manages its users’ email addresses; use it only when that trust is justified. Google authority applies to Gmail addresses and hosted Workspace addresses with a matching `hd`.

New OIDC accounts receive the initial display name and picture from the provider. Subsequent sign-ins preserve the internal name and existing picture; when no picture is stored, the first available provider picture initializes it. Account email is never overwritten by provider profile synchronization. Observed email, verification state and preferred username are stored on the identity and may change on subsequent sign-ins. The `profile` scope is required for providers such as Google that include `picture` in the ID token.

For recovery, retain a local administrator. SSO-only setups must ensure an administrator can be provisioned under these rules without colliding with an existing local account.

**Disabling users:** a disabled user cannot sign in via SSO or local login. All their sessions are revoked when disabled.

## Role mapping and access policy

Each provider can optionally map values from its validated ID token's `roles` or `groups` claim to `admin`, `operator`, or `viewer`. Configure only claims your provider controls and issues to this application. For example, with a named provider `entra`:

```bash
OPENLICENSD_OIDC_ENTRA_ROLE_SYNC=on_create
OPENLICENSD_OIDC_ENTRA_ROLE_MAPPING_CLAIM=roles
OPENLICENSD_OIDC_ENTRA_ROLE_MAPPING='{"OpenLicensd.Admin":"admin","OpenLicensd.Operator":"operator","OpenLicensd.Viewer":"viewer"}'
OPENLICENSD_OIDC_ENTRA_ACCESS_POLICY_CLAIM=roles
OPENLICENSD_OIDC_ENTRA_ACCESS_ALLOWED_VALUES=OpenLicensd.Admin,OpenLicensd.Operator,OpenLicensd.Viewer
```

For legacy single-provider configuration omit `ENTRA_` from each variable. The equivalent Helm provider values are `roleSync: on_create`, `roleMapping: {claim: roles, mappings: {OpenLicensd.Admin: admin}}`, and optionally `accessPolicy: {claim: roles, allowedValues: [OpenLicensd.Admin]}`. The same values are available under `config.oidc` for the legacy provider. Access allowed values are comma-separated in environment variables; values containing commas are not supported.

An explicit subject or Entra Object ID administrator selector takes precedence, followed by an authoritative verified administrator email, claim mapping, and the default role. When multiple mapped values match, `admin` takes precedence over `operator`, then `viewer`. Mapping happens only when creating an internal user. Later sign-ins, links, provider changes and claim changes do not alter existing roles or revoke privileges; administrators can manage roles locally.

The optional access allowlist is separate: it is enforced on every provider sign-in and denies missing, malformed or nonmatching claims, including for existing users. A denied future sign-in does not revoke existing sessions. Removing an IdP app role does not change an existing OpenLicensd role, and removing a group does not automatically revoke existing sessions. Disable the OpenLicensd user for immediate account-level revocation, or revoke an external identity to block that method. Absolute session lifetime bounds otherwise active sessions. Both features accept a string or an array containing only strings. Missing, malformed or Entra group-overage claims grant no mapped role and fall back to the configured default; access policies deny such claims. OpenLicensd logs a diagnostic without claim values and never follows overage URLs or calls Microsoft Graph. Independent administrator selectors can still grant admin when a mapping claim is absent. Avoid an elevated default role when incomplete claims must not confer privileges.

In Microsoft Entra, define application roles such as `OpenLicensd.Admin`, `OpenLicensd.Operator`, and `OpenLicensd.Viewer` on the application registration, assign users or groups to those roles for the enterprise application, and configure the role mapping above. Confirm the application ID token contains the expected `roles` values. Group claims may be omitted on overage, so app roles avoid that dependency; access tokens and Microsoft Graph are not used for these decisions.

## Managing linked identities

To link another provider, open **Account security**, select **Link**, and complete the requested fresh authentication. After the provider verifies the new identity, review its displayed details and explicitly confirm or cancel the link in the same browser. Linking preserves the account and its role. An identity reserved for another user cannot be linked.

Sensitive operations require a fresh, session-bound, single-use proof for the relevant operation within five minutes. A local account can reauthenticate with its password. An OIDC identity must belong to the same user and return a signed, recent `auth_time` after an authorization request with `max_age=0` and `prompt=login`. The signed authentication time must not predate the request start by more than one minute (to tolerate clock skew), must be no more than one minute in the future, and must be less than five minutes old. Providers that do not return a usable `auth_time` cannot provide OIDC step-up; use another linked method or administrator recovery. A newly created session alone is not proof of fresh authentication.

Unlinking requires fresh authentication and another usable sign-in method. The identity becomes **detached**, its identity-associated sessions are revoked, and its issuer and subject remain reserved for the original account. The same account may deliberately relink it through the verified flow. A usable local method requires local login, a valid email and password; a linked OIDC identity counts only when an enabled provider has the same issuer. Historical OIDC sessions without an attributable identity are revoked by migration 021 and must sign in again.

Administrators can inspect identities, revoke an identity, restore a revoked identity to its original enabled user, release a detached or revoked reservation, and revoke a user's sessions. These actions require explicit confirmation and fresh administrator authentication. Revocation blocks sign-in, automatic provisioning, email linking, and self-service relinking regardless of administrator selectors or role mappings. Release permits future provisioning or reassignment; it transfers neither roles nor resources. Deleting a user leaves its identities revoked and reserved without an owner; an administrator must release them before reassignment. Identity operations are recorded in the audit log without tokens or raw claims.

The administrator API can also pre-provision an identity with `POST /api/v1/users/{id}/identities`, providing the configured provider ID, its exact immutable issuer-scoped `sub` as `subject`, and `confirm: true`. Verify the subject with the identity provider through a trusted channel: an email address, username, or Entra Object ID is not a substitute for the OIDC subject. Normal token and provider policy checks still apply at sign-in.

Disabling or removing a provider prevents new sign-ins and, by default, preserves existing sessions. Set `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE=true` (Helm: `config.oidc.sessionPolicy.revokeOnProviderDisable`) to revoke sessions associated with issuers no longer configured. Startup only applies this policy after configured provider discovery succeeds; an IdP discovery outage does not itself revoke sessions. Roll out consistent configuration to all replicas in a coordinated deployment: an older or differently configured replica can otherwise continue issuing sessions or apply a different issuer set. This revokes OpenLicensd sessions, not the IdP session. Provider aliases may change without changing an identity when its issuer and subject remain the same.

Session inactivity is controlled by `OPENLICENSD_SESSION_TTL_HOURS` and each session also has a fixed absolute limit, `OPENLICENSD_SESSION_MAX_LIFETIME_HOURS` (default 168 hours). Activity renews the session and browser cookies only up to the absolute limit. Configuration changes apply to newly created sessions; existing sessions retain their stored limit.

### Upgrading deployments with multiple replicas

Before enabling identity linking, stop or replace all older replicas so that only versions supporting the transaction purpose are handling authentication. Older binaries do not enforce the new operation binding. Complete the database migration and deploy the upgraded version across all replicas before resuming authentication; users should restart any interrupted sign-in or linking flow. Back up PostgreSQL before upgrading, and account for identity changes made after that backup when planning a rollback.

## Provider setup walkthroughs

Verify console steps against your provider's current documentation — UIs change frequently.

### Google Workspace / Google Cloud

**Issuer URL:** `https://accounts.google.com`

1. Open [Google Cloud Console](https://console.cloud.google.com/) → **APIs & Services** → **OAuth consent screen**. Configure the consent screen (Internal for Workspace, External for testing).
2. Go to **Credentials** → **Create credentials** → **OAuth client ID**.
3. Application type: **Web application**.
4. **Authorized redirect URIs:** add `https://<your-host>/api/v1/auth/oidc/callback`.
5. Copy the **Client ID** and **Client secret** into your OpenLicensd configuration.
6. Scopes: `openid`, `profile`, and `email` are requested by default.

Google does not expose group membership in standard OIDC claims, so OpenLicensd manages roles locally.

### Microsoft Entra ID (Azure AD)

**Issuer URL:** `https://login.microsoftonline.com/<tenant-id>/v2.0`

1. Open [Microsoft Entra admin center](https://entra.microsoft.com/) → **Applications** → **App registrations** → **New registration**.
2. Name the app, select supported account types, and set **Redirect URI** to **Web** with `https://<your-host>/api/v1/auth/oidc/callback`.
3. After creation, copy the **Application (client) ID** and **Directory (tenant) ID**.
4. Go to **Certificates & secrets** → **New client secret**. Copy the secret value.
5. Request `openid,profile,email`. Email is optional; Entra may omit `email_verified` even when it supplies an email.
6. Configure a tenant-specific v2 issuer and the following settings (no Microsoft Graph is required):

```bash
OPENLICENSD_OIDC_PROVIDER_TYPE=entra
OPENLICENSD_OIDC_ISSUER_URL=https://login.microsoftonline.com/<tenant-id>/v2.0
OPENLICENSD_OIDC_TENANT_ID=<tenant-id>
OPENLICENSD_OIDC_IDENTITY_POLICY=trusted_issuer
OPENLICENSD_OIDC_EMAIL_AUTHORITY=none
OPENLICENSD_OIDC_AUTO_PROVISION=true
OPENLICENSD_OIDC_DEFAULT_ROLE=viewer
OPENLICENSD_OIDC_ADMIN_OBJECT_IDS=<administrator-object-id>
```

Find a user's Object ID in Entra's user details. Alternatively configure exact, case-sensitive `OPENLICENSD_OIDC_ADMIN_SUBJECTS`. Selectors apply only at first account creation; existing roles remain locally managed. Do not configure administrator emails for Entra. Retain a separate local administrator for recovery. A tenant-specific issuer can include guest users: use Enterprise Application assignment requirements and app-role assignments to restrict access. `common`, `organizations`, `consumers`, and personal Microsoft accounts are not supported.

The Helm equivalent keeps the client secret in a Secret (or an existing ExternalSecret):

```yaml
config:
  oidc:
    enabled: true
    providerName: Microsoft
    providerType: entra
    issuerUrl: "https://login.microsoftonline.com/<tenant-id>/v2.0"
    tenantId: "<tenant-id>"
    clientId: "<client-id>"
    redirectUrl: "https://licenses.example.com/api/v1/auth/oidc/callback"
    identityPolicy: trusted_issuer
    emailAuthority: none
    autoProvision: true
    autoLinkByEmail: false
    defaultRole: viewer
    adminObjectIds: "<administrator-object-id>"
secret:
  data:
    oidcClientSecret: "<client-secret>"
```

Entra email claims are observed metadata, not trusted account email or proof of ownership. A matching existing account blocks automatic provisioning until the conflict is resolved. An administrator may establish an account email before enabling a local password. Switching from Google does not remap its historical identities; use [explicit linking](#managing-linked-identities) to add Entra to an existing account. Real Entra login validation is required before release.

### Keycloak

**Issuer URL:** `https://<keycloak-host>/realms/<realm>`

1. Open your realm → **Clients** → **Create client**.
2. Client type: **OpenID Connect**. Client ID: e.g. `openlicensd`.
3. Enable **Client authentication** (confidential client).
4. Valid redirect URIs: `https://<your-host>/api/v1/auth/oidc/callback`.
5. Copy the client secret from the **Credentials** tab.
6. Ensure the client has `openid`, `profile`, and `email` scopes (default realm scopes usually include these).

### Okta

**Issuer URL:** `https://<your-org>.okta.com/oauth2/default` (or your custom authorization server)

1. Open Okta Admin → **Applications** → **Create App Integration**.
2. Sign-in method: **OIDC**, Application type: **Web Application**.
3. Sign-in redirect URI: `https://<your-host>/api/v1/auth/oidc/callback`.
4. Copy **Client ID** and **Client secret**.
5. Assign users or groups who should access OpenLicensd.

### GitLab

**Issuer URL:** `https://gitlab.com` (or your self-managed GitLab URL)

1. Open **User Settings** → **Applications** (for personal) or **Admin** → **Applications** (instance-wide).
2. Add a new application with redirect URI `https://<your-host>/api/v1/auth/oidc/callback`.
3. Scopes: `openid`, `profile`, `email`.
4. Copy **Application ID** (client ID) and **Secret**.

## Kubernetes / Helm

Add OIDC settings under `config.oidc` in `values.yaml` and store the client secret in the chart Secret:

```yaml
config:
  oidc:
    enabled: true
    issuerUrl: "https://login.microsoftonline.com/<tenant-id>/v2.0"
    clientId: "your-client-id"
    redirectUrl: "https://licenses.example.com/api/v1/auth/oidc/callback"
    defaultRole: viewer
    providerName: "Microsoft"
    adminEmails: "admin@example.com"

secret:
  data:
    oidcClientSecret: "your-client-secret"
```

For `secret.mode: existing` or `externalSecrets`, ensure the Secret contains `OPENLICENSD_OIDC_CLIENT_SECRET`.

## Troubleshooting

| Symptom | Likely cause | Fix |
|---------|--------------|-----|
| Process exits at startup with `discover oidc provider` | Wrong or unreachable issuer URL | Fix `OPENLICENSD_OIDC_ISSUER_URL`; verify IdP discovery from the pod |
| `redirect_uri_mismatch` from IdP | Redirect URI in IdP does not match config | Align IdP registration with `OPENLICENSD_OIDC_REDIRECT_URL` exactly |
| Login page shows `Single sign-on failed` | Callback error (invalid state, token exchange, or identity policy) | Check server logs for `oidc callback failed` with a `reason` code; verify the client secret, issuer URL, identity policy and any configured access policy |
| SSO button missing | OIDC not enabled or `/auth/providers` unreachable | Set `OPENLICENSD_OIDC_ENABLED=true` and restart |
| Session not set after SSO | `OPENLICENSD_COOKIE_SECURE=true` over plain HTTP | Use HTTPS in production, or set `OPENLICENSD_COOKIE_SECURE=false` for local HTTP only |
| `invalid id token` / clock errors | Server clock skew | Sync NTP on the OpenLicensd host |
| User created but wrong role | Default role or admin email list | Adjust `OPENLICENSD_OIDC_DEFAULT_ROLE` or `OPENLICENSD_OIDC_ADMIN_EMAILS`; change role in Users UI |
| Locked out with SSO-only | No admin provisioned | Temporarily re-enable local login; admin email selectors require an authoritative verified email |

Callback failures log `oidc callback failed` with a bounded `reason` attribute, including `state_missing`, `browser_binding_missing`, `browser_binding_invalid`, `transaction_invalid`, `callback_invalid`, `provider_error`, `code_missing`, `exchange_failed`, `token_validation_failed`, `email_missing`, `email_unverified`, `invalid_tenant`, `invalid_object_id`, `identity_policy_failed`, `access_denied`, `account_link_required`, `auto_provision_disabled`, `user_disabled`, `identity_revoked`, `identity_detached`, `identity_inactive`, `identity_conflict`, `store_error`, and `session_creation_failed`. These messages do not log underlying token exchange errors or token claims.

For a full symptom table and log message reference, see [troubleshooting.md](troubleshooting.md).

## Security notes

- Generic and Google providers require `email_verified=true`; only explicitly configured tenant-specific Entra may omit it.
- Store `OPENLICENSD_OIDC_CLIENT_SECRET` in a secrets manager or Kubernetes Secret — never commit it to version control.
- PKCE (`S256`) is used for the authorization code flow even with a confidential client.
- OIDC flow cookies (`state`, `nonce`, PKCE verifier) are short-lived, `httpOnly`, and `SameSite=Lax` so they survive the cross-site redirect from the IdP.
- Session cookies remain `SameSite=Strict` and `httpOnly`.
- Keep at least one break-glass local admin (bootstrap account) when using SSO alongside local login.
- Disabling a user revokes all active sessions immediately.


## Upgrading existing OIDC identities

Before enabling an additional provider, use this sequence:

1. Back up PostgreSQL, record the old provider settings, and verify a local recovery administrator can sign in.
2. Confirm the exact single historical issuer independently of the new configuration. Set `OPENLICENSD_OIDC_LEGACY_ISSUER` (or Helm `config.oidc.legacyIssuer`) if legacy OIDC users exist.
3. Stop old replicas and deploy the upgraded version across all replicas. Do not mix authentication writes from old and new binaries.
4. Check the startup migration log, then verify existing user IDs, roles, licenses, API tokens, sessions, and login. Repair missing subjects or identity ownership conflicts before enabling SSO.
5. Remove the temporary issuer setting and restart to verify that the persisted completion marker is sufficient. Enable additional providers only after validation; link identities explicitly when users need both providers.

An application image rollback is not universally safe. Before new-format identities or email-less users are created, assess the additive schema against the exact old version and test it on a restored copy; compatibility is not guaranteed. After multiple identities or email-less users exist, an old version can misinterpret or reject data. The supported recovery is to restore the pre-upgrade database backup with the old application and recorded settings, or use a separately tested compatibility migration. Restoring a backup loses changes made after it was taken.

OIDC identities are stored separately from users and identified by the validated issuer and subject. Historical records did not record their issuer. Before upgrading, back up PostgreSQL and confirm that **all** historical OIDC identities came from one issuer. Stop old replicas and prevent mixed-version authentication writes during the upgrade. For a Google-only installation set `OPENLICENSD_OIDC_LEGACY_ISSUER=https://accounts.google.com`, or set Helm `config.oidc.legacyIssuer` to that value. Other single-issuer installations must specify their own exact historical issuer. Do not infer it from the current provider. Installations with multiple historical issuers require an administrator-assisted database migration before upgrading.

Follow the deployment-specific [controlled upgrade and verification procedure](upgrade.md#historical-oidc-identity-upgrade-migration-016), including Secret migration when switching to named providers. The backfill runs transactionally once and logs `legacy oidc identity migration completed` with the issuer and count. Verify existing user IDs, roles and login, then remove the setting. If identities are pending without a historical issuer, or migration fails, OIDC is disabled and local login remains available. If local login is disabled, startup fails with recovery instructions. Configure a local recovery administrator before upgrading where possible. Missing subjects or ownership conflicts require administrator repair. Back up before repair; never reassign identities by email. The migration setting can be supplied even when OIDC is disabled.

Automatic email-based linking is disabled by default. When explicitly enabled it requires a verified, authoritative email and an enabled local account with no external identity. Entra cannot use email linking or email administrator selectors. Existing issuer-migrated users retain their roles. Rollback requires restoring a pre-upgrade backup or a separately validated compatibility migration; restoration can lose changes made since the backup.

Migration `017_nullable_user_email.sql` allows OIDC-only accounts without an account email and requires an email for password-backed accounts. Back up PostgreSQL before upgrading; rolling back to a version that requires email needs a validated compatibility migration or database restore and may lose post-backup changes.

## Provider compatibility and validation

The automated suite uses synthetic claims and locally hosted mock OIDC endpoints with signed tokens. It does not use real identity-provider credentials.

| Provider | Adapter and policy | Validation evidence |
|----------|--------------------|---------------------|
| Google | `google`, `verified_email` | Synthetic Google issuer/email-authority policy tests and local signed-token protocol tests; real hosted sign-in remains to be validated |
| Microsoft Entra ID | `entra`, `trusted_issuer` | Synthetic tenant, Object ID, role, and email-less policy tests and local signed-token protocol tests; real hosted sign-in remains to be validated |
| Generic OIDC | `generic`, `verified_email` | Local mock discovery, JWKS, signed-token, callback, and multi-provider integration tests |
| Keycloak, Okta, Auth0, Authentik, other OIDC | `generic`, `verified_email` | No provider-specific validation has been performed |

See the [authentication security review](oidc-security-review.md) for the automated coverage and remaining release checks.


## Multiple providers

Set `OPENLICENSD_OIDC_ENABLED=true` and `OPENLICENSD_OIDC_PROVIDERS=google,entra` to configure named providers. Each name uses the prefix `OPENLICENSD_OIDC_<UPPERCASE_ID>_` and its own `ISSUER_URL`, `CLIENT_ID`, `CLIENT_SECRET`, `REDIRECT_URL`, `NAME`, `TYPE`, `SCOPES`, identity and email policies, provisioning options, role, and administrator selectors. See `.env.example` for an example. IDs must match `[a-z][a-z0-9_]{0,31}`; `default`, `login`, `callback`, and `provider` are reserved. Duplicate IDs and issuers are rejected. The callback path for each provider is `/api/v1/auth/oidc/<id>/callback`. Provider IDs are aliases: identities are still resolved by validated issuer and subject.

Do not combine named settings with legacy single-provider variables. The global `OPENLICENSD_OIDC_LEGACY_ISSUER` remains valid with either configuration for the one-time historical migration. With no provider list, the legacy provider remains `default` and its original login and callback URLs continue to work. A named-provider deployment does not expose those legacy routes.

Helm supports a map at `config.oidc.providers` and a matching `secret.data.oidcClientSecrets` map when the chart creates its Secret; see `charts/openlicensd/ci/oidc-providers-values.yaml` for a complete example. Existing Secrets and ExternalSecrets must expose keys such as `OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET`. Provider client secrets never belong in the ConfigMap. Helm emits providers in sorted ID order; environment configuration preserves the order in `OPENLICENSD_OIDC_PROVIDERS`.

Login transactions are short-lived, encrypted with a per-flow browser cookie, bound to the provider and client, stored in PostgreSQL, and consumed once. This supports multiple browser tabs and replicas without sticky sessions. Expired records are removed periodically in bounded batches; expired transactions cannot be consumed while awaiting cleanup. Session records retain the actual provider ID and identity; older sessions are not assigned fabricated identities. Migration `018_oidc_transactions_sessions.sql` adds the transaction table and session references; existing session identity fields remain null. In-flight logins started before the upgrade must be restarted; avoid mixed old and new replicas during the transition because their transaction formats differ. Restoring a pre-upgrade backup can lose subsequent changes; test any schema rollback against a backup first.
