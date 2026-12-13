# OIDC authentication security review

This review describes the implementation and the scope of its automated evidence. Synthetic identities and local mock providers are used throughout; they do not establish compatibility with a hosted provider.

| Area | Controls and evidence |
|------|-----------------------|
| ID tokens | `oidc.Client.Exchange` verifies the issuer, audience, signature and expiration through the OIDC verifier, checks `azp` and nonce, and parses claims only after verification. Signed mock-provider tests reject invalid issuer, audience, expiration, signature, nonce, `azp`, and malformed email verification; they also exercise signing-key rotation. |
| Browser flow | PKCE S256, random state and nonce, encrypted browser-bound transactions, expiry, provider/client/redirect bindings, and single-use database consumption protect the callback. Tests exercise wrong providers and browsers, concurrent tabs, replica switching, expiry, replay, and PKCE verifier rejection. Relative return paths are validated against open redirects. |
| Identity resolution | Identity ownership is scoped to the validated issuer and subject. Entra validates a tenant-specific issuer and tenant ID; email authority is separate from email verification. Provisioning and explicit linking avoid untrusted email collisions. Tests cover equal subjects at different issuers, administrator selectors, disabled users, linking conflicts, and manual role preservation. |
| Linking and sessions | Linking requires a scoped, single-use fresh authentication proof, CSRF, explicit initiation, provider/browser/purpose binding and same-origin confirmation. The Strict session cookie is retained. Unlinking reserves the detached identity, checks remaining usable methods, revokes attributable sessions, and records an audit event atomically. Historical OIDC sessions without an identity reference are revoked by migration rather than assigned a guessed identity. |
| Legacy migration | The schema snapshots legacy OIDC users and the backfill requires one explicitly confirmed historical HTTPS issuer. PostgreSQL transactions and an advisory lock serialize migration; ownership conflicts fail and completion is persisted. Isolated-schema tests exercise missing configuration, conflict rollback, concurrent attempts, unchanged users and resources, removal of the temporary setting, and prevention of identity resurrection. |
| Authorization and operations | The configured provider chooses trusted `roles` or `groups` claim mappings; roles are assigned only on creation. Optional access policies deny incomplete claims on each login. Overage URLs and access tokens are not used. Logs avoid token and claim values, and OIDC metrics use only configured provider IDs and bounded outcomes. |

## Remaining release checks

- Run and record real hosted Google and Microsoft Entra login, multi-provider linking, and role-claim checks in controlled test tenants. These have not yet been validated against real providers.
- Validate any other provider against the actual deployment before making provider-specific compatibility claims.
- Exercise the upgrade and rollback plan against a representative backup. The migration test constructs an isolated legacy snapshot; it is not a substitute for testing every historical release or production dataset.
- The current project UI uses TypeScript 7 while `vue-tsc` depends on a TypeScript compiler API not exported by that version; UI type checking is tracked in [#114](https://github.com/alvarorg14/openlicensd/issues/114). Do not treat the UI build as a typecheck.
- Re-run the vulnerability scan against the release commit and current database. The source module specifies Go 1.27.4; scan results can change over time.

Do not put real ID tokens, client secrets, or user identifiers in test fixtures, logs, or review artifacts. See [OIDC SSO](oidc-sso.md) for deployment, recovery, and provider compatibility guidance.
