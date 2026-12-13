# Microsoft Entra ID

OpenLicensd supports the tenant-specific v2 workforce issuer with the `entra` adapter and `trusted_issuer` identity policy. Synthetic tenant, Object ID, and signed-token tests cover the adapter; a real hosted Entra sign-in is still required for release validation. Validate the actual tenant and recovery procedure before production use.

1. In the [Microsoft Entra admin center](https://entra.microsoft.com/), create an application registration for **Accounts in this organizational directory only**. Under **Authentication**, add a **Web** platform redirect URI, such as `https://licenses.example.com/api/v1/auth/oidc/entra/callback` for a named provider. Microsoft documents [app registration](https://learn.microsoft.com/en-us/graph/auth-register-app-v2) and [Web redirect URIs](https://learn.microsoft.com/entra/identity-platform/how-to-add-redirect-uri).
2. Record the **Application (client) ID** and **Directory (tenant) ID**. Under **Certificates & secrets**, create a client secret and record its **value**, not its secret ID. Track its expiry and rotate before expiration; update the deployment Secret and restart pods as needed.
3. Request `openid,profile,email`. Normal OpenLicensd login does not require Microsoft Graph. Email is optional and may be absent from the ID token.
4. Configure the tenant UUID and matching `https://login.microsoftonline.com/TENANT_UUID/v2.0` issuer. Use `identityPolicy: trusted_issuer`, `emailAuthority: none`, and retain local recovery during setup.

A missing `email_verified` claim is accepted only under the supported Entra trusted-issuer policy. Explicit false, null, and malformed values are rejected. Entra email is observed metadata, not authority for email linking or administrator assignment. An email-less user can sign in; an administrator can set an account email before enabling a local password.

## Environment

<<< ../../examples/oidc/entra.env.example

Use as a protected `oidc.env` for Compose or inject it into a standalone container or binary. Replace the sample tenant UUID, client ID, secret, and callback. Supply database and bootstrap settings separately; see [deployment](deployment.md).

## Helm

<<< ../../examples/oidc/entra-values.yaml

Replace all placeholders and use a managed Secret for real credentials. The example uses a named provider; the legacy mode uses `/api/v1/auth/oidc/callback` instead. For existing Secrets and ExternalSecrets see [deployment](deployment.md#kubernetes-secrets).

## Administrators, roles, and guests

Use the user's immutable Entra **Object ID** in `OPENLICENSD_OIDC_ENTRA_ADMIN_OBJECT_IDS` or the exact OIDC subject in `OPENLICENSD_OIDC_ENTRA_ADMIN_SUBJECTS`. The Object ID is neither the application's client ID nor necessarily the OIDC `sub`; administrative pre-provisioning expects `sub`. Selectors grant a role only on creation. Do not configure Entra administrator email selectors.

A tenant-specific issuer can include guest users. Configure Enterprise Application assignment requirements and app-role assignments if access must be restricted; see Microsoft's [assignment guidance](https://learn.microsoft.com/en-us/entra/identity-platform/howto-restrict-your-app-to-a-set-of-users). App roles or group claims can be mapped to initial OpenLicensd roles and used in a separate access policy. Missing, malformed, and group-overage claims cannot satisfy an allowlist; OpenLicensd does not call Microsoft Graph to expand groups. See [authorization](authorization.md) and Microsoft's [group-overage documentation](https://learn.microsoft.com/en-us/troubleshoot/entra/entra-id/app-integration/get-signed-in-users-groups-in-access-token).

For the missing `email_verified` issue, check that the issuer, tenant, adapter and trusted-issuer policy match; never fabricate the claim or bypass token verification. See [troubleshooting](troubleshooting.md), [account linking](account-linking.md), and [provider transition](provider-transition.md).
