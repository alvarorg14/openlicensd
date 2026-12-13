# Authentication security

## Implemented controls

OpenLicensd verifies ID-token signatures, issuer, audience, authorized party where applicable, expiration and nonce. Authorization code requests use state and PKCE. The server stores an encrypted transaction bound to a browser cookie, provider, client and callback in PostgreSQL; it expires and is consumed once. Provider-specific policy validates claims before resolving the exact issuer and subject. This limits provider mix-up and prevents matching email from becoming an identity key. [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html) specifies these protocol concepts.

Email verification and email authority are distinct: a verified address is not automatically authoritative for account linking or initial administrator selection. Automatic email linking is disabled by default; when enabled it requires a trusted authoritative assertion and an eligible local account. Users can instead explicitly review and confirm a browser-bound link. Roles are assigned only at account creation; linking does not transfer resources or privileges. Access policies are checked at sign-in.

Identity detach and revoke preserve issuer/subject reservations, so the same identity cannot silently reprovision. Identity and user transitions serialize with session creation. Sensitive operations require a user- and session-bound, scoped, single-use fresh authentication proof. OIDC step-up requests `max_age=0` and `prompt=login`, then checks signed `auth_time`: it must not predate the request start by more than one minute, be more than one minute in the future, or be five minutes old. A provider that cannot supply it cannot provide this step-up. Session writes require the CSRF cookie and header. Secrets, tokens and authorization codes are excluded from OIDC flow logs.

## Sessions and revocation

Sessions expire after inactivity and have a fixed absolute lifetime. Revocation of an identity revokes attributable OpenLicensd sessions; disabling a user revokes all its sessions. Historical OIDC sessions without identity attribution are revoked during migration, rather than assigned a guessed provider. These actions do not revoke the IdP session. Removing a provider normally preserves sessions; `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE=true` opts into revoking sessions for issuers no longer configured. Provider discovery failure does not itself revoke sessions. Coordinate provider configuration across replicas before using that policy.

## Operator requirements and limitations

Protect client secrets and database access, use HTTPS and secure cookies, restrict trusted proxies, maintain a verified backup and an administrator recovery path, and coordinate upgrades that change authentication writers. Test your provider's actual claims and step-up behavior. A tenant-specific Entra issuer can include guests; configure assignments and access policy as required. Group overage is not resolved through Microsoft Graph. IdP role removal does not continuously update existing OpenLicensd roles or immediately revoke all sessions. The absolute lifetime bounds sessions that have not otherwise been revoked.

The [compatibility matrix](compatibility.md) separates mock/synthetic evidence from hosted-provider validation. See [migration](migration.md), [deployment](deployment.md), and the [security review](../oidc-security-review.md) for operational limitations and remaining release checks.
