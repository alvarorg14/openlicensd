# OIDC Single Sign-On (SSO)

OpenID Connect (OIDC) lets an identity provider authenticate users for OpenLicensd. You may keep local email/password login, use a legacy single provider, or configure multiple named providers. Google, tenant-specific Microsoft Entra ID, and generic OIDC adapters have different claim and email-authority requirements. Initial roles can use trusted provider claims; subsequent role changes remain local. See [getting started](oidc/getting-started.md), [Google](oidc/google.md), [Microsoft Entra](oidc/microsoft-entra-id.md), [generic providers](oidc/generic.md), and [migration](oidc/migration.md).

One internal user can have a local password and multiple linked external identities. Each external identity is identified by its exact issuer and subject. Matching emails do not automatically establish common ownership. Unknown identities can be provisioned according to provider policy; linking requires an authenticated user to review and confirm the new method. Detached and revoked identities remain reserved until an administrator explicitly releases them. OpenLicensd does not continuously synchronize provider roles, group membership, or account disablement.

```mermaid
flowchart TD
    G[Google identity] --> U[OpenLicensd user]
    E[Microsoft Entra identity] --> U
    L[Local password] --> U
    U --> R[OpenLicensd role]
    U --> A[Associated resources]
```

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

The complete environment, defaults, and Helm mapping are maintained in the [configuration reference](configuration.md#oidc-sso-optional). The [OIDC configuration guide](oidc/configuration.md) explains policy choices and named-provider prefixes. At least one of local login or OIDC must be enabled.

### Minimal example

```bash
OPENLICENSD_OIDC_ENABLED=true
OPENLICENSD_OIDC_ISSUER_URL=https://accounts.google.com
OPENLICENSD_OIDC_CLIENT_ID=your-client-id.apps.googleusercontent.com
OPENLICENSD_OIDC_CLIENT_SECRET=your-client-secret
OPENLICENSD_OIDC_REDIRECT_URL=https://licenses.example.com/api/v1/auth/oidc/callback
OPENLICENSD_OIDC_DEFAULT_ROLE=viewer
OPENLICENSD_OIDC_PROVIDER_NAME=Google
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

An unknown issuer/subject may be provisioned when enabled for that provider. Initial roles use provider-scoped selectors or claim mappings; existing roles stay locally managed. Existing account email is not overwritten by an IdP. See [authorization](oidc/authorization.md) and [profile synchronization](oidc/account-linking.md#profile-synchronization).

## Role mapping and access policy

Use trusted `roles` or `groups` ID-token claims for initial role mapping or an optional sign-in allowlist. See [roles and access policies](oidc/authorization.md) for precedence, incomplete claims, and session limitations.

## Managing linked identities

Users can review, confirm, cancel, or unlink methods in **Account security**. Administrators can inspect, revoke, restore, release, or provision identities with scoped fresh authentication. See [account linking and lifecycle](oidc/account-linking.md) for recovery and last-method protections.

### Upgrading deployments with multiple replicas

Stop incompatible old authentication writers before migration and coordinate provider configuration across replicas. See [migration](oidc/migration.md) and [scaling](scaling.md).

## Provider setup walkthroughs

### Google Workspace / Google Cloud

See the [Google guide](oidc/google.md) for application registration, email authority, and configuration examples.

### Microsoft Entra ID (Azure AD)

See the [Microsoft Entra guide](oidc/microsoft-entra-id.md) for the tenant-specific adapter, trusted-issuer policy, examples, and guest and group limitations.

### Keycloak

See [generic OIDC](oidc/generic.md); provider-specific hosted validation has not been recorded.

### Okta

See [generic OIDC](oidc/generic.md); provider-specific hosted validation has not been recorded.

### GitLab

See [generic OIDC](oidc/generic.md); provider-specific hosted validation has not been recorded.

## Kubernetes / Helm

Use the [deployment guide](oidc/deployment.md) and the validated [provider examples](oidc/multiple-providers.md#helm). It covers existing Secrets, ExternalSecrets, callbacks, and coordinated upgrades.

## Troubleshooting

See [OIDC troubleshooting](oidc/troubleshooting.md) for current reason codes, evidence, and safe remediation.

## Security notes

See [authentication security](oidc/security.md) for implemented protocol controls, email authority, identity lifecycle, session behavior, operational requirements, and limitations.

## Upgrading existing OIDC identities

See the dedicated [migration guide](oidc/migration.md) for historical issuer confirmation, controlled shutdown, verification, rollback, and all installation scenarios. Provider switching is a separate [transition](oidc/provider-transition.md).

## Provider compatibility and validation

See the [compatibility matrix](oidc/compatibility.md) for synthetic, mock, and hosted-provider validation status.

## Multiple providers

See [multiple providers](oidc/multiple-providers.md) for legacy versus named mode, exact callback paths, secret keys, and complete environment and Helm examples.
