# OIDC troubleshooting

Users see a generic SSO error to avoid exposing account state. An administrator can correlate the request ID with structured `oidc callback failed` logs. Logs include the configured provider ID, operation and a bounded reason; do not collect tokens, codes or client secrets. Configuration and discovery failures happen at startup and may prevent the service from starting.

| Symptom or reason | Meaning and evidence | Safe action |
|-------------------|----------------------|-------------|
| Missing login button or 404 | Provider disabled, configuration rejected, or `/auth/providers` unavailable. | Check startup logs, provider enablement and the endpoint; restart after configuration changes. |
| Startup discovery failure / invalid issuer | Wrong issuer, unreachable IdP, TLS/DNS or blocked egress. | Confirm exact issuer and discovery endpoint from the pod; check TLS, DNS and NetworkPolicy. Keep local recovery available. |
| `provider_error`, redirect mismatch | Provider rejected the request. | Check the provider's admin console and register the exact external callback, including named-provider path. |
| `exchange_failed` | Code exchange failed, including wrong or expired client secret. | Check secret value, expiry, provider registration and pod rollout; do not log the secret. |
| `token_validation_failed` | Signed token, audience, authorized party, nonce, or claim parsing failed. | Check issuer, client ID, signing keys, clock and provider claim types. |
| `state_missing`, `browser_binding_missing`, `browser_binding_invalid` | Missing or invalid callback state or browser binding. | Restart in the same browser, check cookie policy and HTTPS; use insecure cookies only for local HTTP. |
| `transaction_invalid`, `callback_invalid`, `code_missing` | Transaction expired, was consumed or mismatched; callback parameters are invalid. | Start a new flow; check callback and consistent replica configuration. |
| `email_missing`, `email_unverified` | Required email or verification is unavailable. | For generic/Google, configure the provider to supply the required verified claim. For Entra use the supported tenant-specific trusted-issuer policy; never fabricate the claim. |
| `invalid_tenant`, `invalid_object_id` | Entra tenant or user Object ID claim is invalid. | Verify tenant UUID, issuer and Entra adapter; an application's client ID is not a user's Object ID. |
| `auto_provision_disabled`, `account_link_required` | Unknown identity cannot create an account, or an account email collision needs explicit linking. | Administrator verifies ownership and uses the supported link or immutable-subject provisioning flow; do not merge based on email. |
| `identity_revoked`, `identity_detached`, `identity_inactive`, `identity_conflict` | Identity is blocked, reserved, or ownership changed. | Administrator inspects identity lifecycle state and deliberately restores, releases, or asks the original user to relink as appropriate. |
| `user_disabled`, `access_denied` | Account disabled or provider allowlist rejected claims. | Administrator checks account state and configured claim values; missing, malformed, or group-overage claims cannot satisfy the policy. |
| Fresh authentication required | Session lacks a current scoped proof, or IdP lacks usable `auth_time`. | Reauthenticate with a linked local password or another capable provider; use administrator recovery if necessary. |
| Wrong initial role or no administrator | Selector, trusted claim or default did not match when the account was created. | Verify the provider-scoped selector and claims; an administrator changes existing roles locally. Use [recovery](../oidc-sso.md#administrator-bootstrap-and-recovery) for lockout. |
| Historical migration unavailable | Confirmed issuer missing, incorrect, or backfill conflict. | Follow [migration](migration.md), inspect startup logs and pending counts, and do not manually mark completion. |
| Mixed legacy/named settings or stale Secret keys | Configuration modes or credential keys conflict. | Remove obsolete legacy settings, update named Secret keys, and restart pods. See [deployment](deployment.md#kubernetes-secrets). |
| `store_error`, `session_creation_failed`, timeout | Database or application session operation failed. | Check database health, request ID and server logs; investigate the underlying operational error without exposing details to users. |

For Entra app roles, group overage and guest access see [Microsoft Entra](microsoft-entra-id.md). For generic providers see [generic OIDC](generic.md). If a provider's discovery temporarily fails, do not interpret it as intentional provider removal.
