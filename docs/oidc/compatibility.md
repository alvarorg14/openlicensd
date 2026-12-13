# Provider compatibility and validation

This matrix records current automated evidence, not a guarantee for every tenant or IdP configuration. Real hosted sign-in is a separate release check.

| Provider | Adapter and policy | Automated validation | Hosted-provider validation |
|----------|--------------------|----------------------|----------------------------|
| Google | `google`, `verified_email` | Synthetic email-authority claims and local signed-token flows | Not yet recorded |
| Microsoft Entra ID | `entra`, `trusted_issuer` | Synthetic tenant, Object ID, email-less and signed-token flows | Not yet recorded |
| Generic OIDC | `generic`, `verified_email` | Local mock discovery, JWKS and signed-token flows | Depends on provider; not yet recorded |
| Keycloak, Okta, Auth0, Authentik, GitLab | `generic`, `verified_email` | No provider-specific result recorded | Not yet recorded |

Providers must satisfy the actual issuer, audience, claim, and policy requirements. See the [security review](../oidc-security-review.md) and [generic provider guide](generic.md).
