# Get started with authentication

Start with a working local administrator and a verified database backup. Add one identity provider, test an ordinary user and an administrator, then add additional providers. Disable local login only after you have tested the [offline recovery procedure](../oidc-sso.md#administrator-bootstrap-and-recovery); SSO-only is not automatically safer in every deployment.

| Goal | Start here |
|------|------------|
| Local login only | [Quick start](../quickstart.md) |
| Sign in with Google | [Google](google.md) |
| Sign in with Microsoft | [Microsoft Entra ID](microsoft-entra-id.md) |
| Another identity provider | [Generic OIDC](generic.md) |
| Offer multiple providers | [Multiple providers](multiple-providers.md) |
| Upgrade an existing OIDC deployment | [Migration](migration.md) |
| Move between providers | [Provider transition](provider-transition.md) |
| Assign initial roles | [Authorization](authorization.md) |
| Recover administrator access | [Recovery](../oidc-sso.md#administrator-bootstrap-and-recovery) |

Use a publicly reachable HTTPS origin and register the exact callback path. Replace every example value, keep client secrets out of source control, and supply database and bootstrap credentials through your deployment's secret mechanism. [Deployment](deployment.md) explains how.
