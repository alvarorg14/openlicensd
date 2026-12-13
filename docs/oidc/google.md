# Google OpenID Connect

Use this guide with a Google account or Workspace tenant. Automated tests cover synthetic Google claim policies and local signed-token flows; a real Google sign-in has not yet been recorded. Validate your own tenant, consent settings, and recovery path before relying on SSO.

1. In Google Cloud, select a project and configure the OAuth consent screen and audience. Choose an audience appropriate for your organization and add test users when required.
2. Create an OAuth client of type **Web application** and register the exact HTTPS callback. For the named `google` provider use `https://licenses.example.com/api/v1/auth/oidc/google/callback`; replace the origin with yours.
3. Copy the client ID and client secret into your secret manager. Request `openid,profile,email` and configure the Google issuer `https://accounts.google.com`.
4. Deploy with local login still enabled. Verify ordinary and administrative sign-in, and retain a tested recovery administrator.

Google's [client setup instructions](https://developers.google.com/identity/oauth2/web/guides/get-google-api-clientid) describe current console steps. The complete named-provider files below are shared with automated configuration and Helm tests. Replace every placeholder, including database credentials and the bootstrap hash; do not commit real secrets.

## Environment

<<< ../../examples/oidc/google.env.example

Use this file as `oidc.env` for the supplied Compose stack, or inject the same variables from a protected environment file into a standalone container or binary. Supply database and bootstrap settings separately as described in [deployment](deployment.md).

## Helm

<<< ../../examples/oidc/google-values.yaml

For production, use an existing Secret or ExternalSecrets instead of committing `secret.data`. See [secret mappings](deployment.md#kubernetes-secrets). The chart's named provider callback differs from the legacy `/api/v1/auth/oidc/callback`.

## Email authority and initial administrators

Google's verified email is authoritative for Gmail, or for a Workspace address when the validated `hd` claim matches its domain. A verified third-party email without the required hosted-domain evidence is not authoritative. This follows the documented [Google verification guidance](https://developers.google.com/identity/sign-in/web/backend-auth); OpenLicensd additionally checks the domain matches `hd`.

By default, automatic provisioning is enabled and creates a `viewer`; automatic email linking is disabled. Configure `OPENLICENSD_OIDC_GOOGLE_ADMIN_SUBJECTS` with exact case-sensitive subjects, or `OPENLICENSD_OIDC_GOOGLE_ADMIN_EMAILS` only for authoritative verified addresses. In Helm these are `adminSubjects` and `adminEmails` arrays under the named provider. Selectors affect account creation only. A matching email alone does not merge accounts. [Account linking](account-linking.md) and [authorization](authorization.md) explain the alternatives.

For missing buttons, consent errors, redirect mismatch, or unverified email, see [troubleshooting](troubleshooting.md). Existing Google installations must first follow [migration](migration.md), retaining the original client registration during the initial upgrade.
