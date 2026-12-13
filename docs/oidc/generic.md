# Generic OpenID Connect providers

Register a confidential web client with your provider, configure its exact issuer and callback, and request `openid` plus any needed `profile` and `email` scopes. OpenLicensd discovers endpoints from the issuer, exchanges an authorization code with PKCE, and validates the signed ID token, issuer, audience, authorized party and nonce. The generic `verified_email` policy also requires a valid email and `email_verified: true`. Optional name, picture and preferred username claims may be absent.

<<< ../../examples/oidc/generic.env.example

This is a named-provider example. Replace the issuer, client credentials and external callback; supply database and bootstrap settings separately. See [deployment](deployment.md) for Compose, Helm, a container, or a binary.

The default `emailAuthority=none` does not use email to authorize automatic linking or administrator assignment. Enable `provider_verified` only when your organization explicitly trusts this issuer's verified email assertions for those decisions. Prefer immutable subject selectors for initial administrators. [Configuration](configuration.md) and [authorization](authorization.md) cover role mappings and access policies.

Keycloak, Okta, Auth0, Authentik and GitLab may be configured through this adapter if their issued claims satisfy the policy. Local mock providers have been tested; no provider-specific hosted validation is recorded for those products. Discovery success alone does not prove compatibility. See [compatibility](compatibility.md) and [troubleshooting](troubleshooting.md).
