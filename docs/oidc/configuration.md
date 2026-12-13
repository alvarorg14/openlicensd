# Authentication configuration

The authoritative environment defaults and legacy Helm mappings are in the [configuration reference](../configuration.md#oidc-sso-optional). The examples in [examples/oidc](../../examples/oidc/README.md) are shared with configuration and Helm tests. Named-provider fields use `OPENLICENSD_OIDC_<UPPERCASE_ID>_`; `NAME` and `TYPE` correspond to legacy `PROVIDER_NAME` and `PROVIDER_TYPE`. Named Helm values live under `config.oidc.providers.<id>`, with credentials under `secret.data.oidcClientSecrets.<id>` when the chart creates its Secret.

| Setting | Meaning |
|---------|---------|
| `IDENTITY_POLICY` | Accepts verified email by default; `trusted_issuer` is restricted to tenant-specific Entra. |
| `EMAIL_AUTHORITY` | Controls whether verified email can authorize initial admin selection or eligible local account linking; `none` is the generic default, with Google inferred for its issuer. |
| `AUTO_PROVISION` | Creates a user for a previously unknown identity; defaults to `true`. |
| `AUTO_LINK_BY_EMAIL` | Allows eligible local account linking when email is authoritative; defaults to `false`. |
| `DEFAULT_ROLE` | Initial role for a new user; defaults to `viewer`. |
| `ADMIN_SUBJECTS`, `ADMIN_OBJECT_IDS`, `ADMIN_EMAILS` | Provider-scoped initial administrator selectors; Object IDs are Entra-only and email requires authority. |
| `ROLE_MAPPING_CLAIM`, `ROLE_MAPPING` | Map trusted `roles` or `groups` ID-token values to initial roles. |
| `ACCESS_POLICY_CLAIM`, `ACCESS_ALLOWED_VALUES` | Restrict every provider sign-in using an allowlist. |
| `OPENLICENSD_OIDC_LEGACY_ISSUER` | Global, one-time confirmed historical issuer; not inferred from a new provider. |
| `OPENLICENSD_SESSION_TTL_HOURS`, `OPENLICENSD_SESSION_MAX_LIFETIME_HOURS` | Inactivity and absolute session limits; defaults are 24 and 168 hours. |
| `OPENLICENSD_OIDC_REVOKE_SESSIONS_ON_PROVIDER_DISABLE` | Opt-in revocation for sessions of removed issuers; default `false`. |

A valid Google provider can use `verified_email` and Google authority; a generic provider may explicitly use `provider_verified` only when trusted. Invalid examples include Entra administrator email selectors, `trusted_issuer` on a generic adapter, an Entra issuer whose tenant does not match `TENANT_ID`, and mixing `OPENLICENSD_OIDC_PROVIDERS` with legacy provider credentials. Issuer and redirect URLs require HTTPS except loopback, and scopes must include `openid`. See [validation and recovery](../oidc-sso.md#url-and-scope-validation) for details.
