# Roles and access policies

OpenLicensd roles are `admin`, `operator`, and `viewer`. For a newly provisioned user, configured immutable administrator subjects or Entra Object IDs and authoritative verified administrator emails grant `admin`; otherwise the most privileged matching role mapping wins (`admin` > `operator` > `viewer`), falling back to the configured default. Existing account roles are not changed by subsequent sign-ins or linking.

The following named-provider Helm fragment maps trusted ID-token app roles and separately requires one allowed role at every sign-in. Merge it under the chosen `config.oidc.providers.<id>` in a complete [provider example](multiple-providers.md#helm):

```yaml
roleSync: on_create
roleMapping:
  claim: roles
  mappings:
    OpenLicensd.Admin: admin
    OpenLicensd.Operator: operator
    OpenLicensd.Viewer: viewer
accessPolicy:
  claim: roles
  allowedValues:
    - OpenLicensd.Admin
    - OpenLicensd.Operator
    - OpenLicensd.Viewer
```

Configure and assign the corresponding app roles or groups at the IdP; Microsoft describes [app roles and assignments](https://learn.microsoft.com/en-us/entra/identity-platform/howto-add-app-roles-in-apps). Only complete strings or arrays of strings from validated `roles` or `groups` ID-token claims are used. Missing, malformed, or overage claims do not satisfy an allowlist; mappings fall back to the default. Independent administrator selectors can still grant admin, so choose a safe default and selector policy.

Removing an IdP role does not automatically change an existing local role or immediately revoke existing sessions. Disable the OpenLicensd user for account-level revocation, revoke an identity to block that method, or explicitly revoke sessions. See [security](security.md) and [account linking](account-linking.md).
