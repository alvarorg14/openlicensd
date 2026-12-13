# Account linking and identity lifecycle

Sign in to the existing account, open **Account security**, select a provider, and complete fresh authentication. After provider authentication, review the displayed identity and explicitly confirm or cancel in the same browser. A newly issued application session is not itself proof of fresh IdP authentication. A local password or a linked provider returning a recent signed `auth_time` can provide the required scoped, single-use proof. Providers without usable `auth_time` cannot perform OIDC step-up; use another linked method or administrator recovery.

| Operation | Effect |
|-----------|--------|
| Unlink | Detaches and reserves the identity for its original account; sessions created through it are revoked. |
| Revoke | Blocks that issuer/subject from sign-in, linking, and automatic provisioning, and revokes its sessions. |
| Restore | Administrator restores a revoked identity to its original enabled user. |
| Release | Administrator explicitly removes an inactive reservation, permitting future provisioning or reassignment; roles and resources do not transfer. |
| Disable user | Prevents that internal account from authenticating and revokes its sessions. |
| Disable provider | Prevents new provider sign-ins; existing session revocation is optional. |
| Delete user | Deletes the internal account and leaves its identities revoked and reserved without an owner. |

Sensitive operations require fresh authentication; administrative release and pre-provisioning also require confirmation. Unlinking protects the last usable authentication method, and administrative safeguards protect the last usable administrator method. Administrators can inspect potential related accounts, but matching provider-observed email does not prove common ownership or trigger a merge. OpenLicensd revocation does not disable the account or session at the identity provider. See [security](security.md) and [recovery](../oidc-sso.md#administrator-bootstrap-and-recovery).

## Profile synchronization

New OIDC accounts receive the initial display name and picture from the provider. Subsequent sign-ins preserve the internal name and existing picture; when no picture is stored, the first available provider picture initializes it. Account email is never overwritten by provider profile synchronization. Observed email, verification state, and preferred username are stored on the identity and may change at sign-in.
