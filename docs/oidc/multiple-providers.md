# Multiple providers

Legacy mode configures one default provider using unprefixed provider fields such as `OPENLICENSD_OIDC_ISSUER_URL`; its callback is `/api/v1/auth/oidc/callback`. Named mode sets `OPENLICENSD_OIDC_PROVIDERS` and prefixes each provider field with its uppercase ID. Use named mode for new deployments with multiple providers; legacy mode remains supported.

IDs match `[a-z][a-z0-9_]{0,31}`. `default`, `login`, `callback`, and `provider` are reserved. Duplicate IDs or issuers and mixed legacy/named provider settings are rejected. The global historical migration issuer is allowed in both modes. Each provider has independent credentials, callback, identity policy, role mapping, and administrator selectors. Environment provider order follows the list; Helm renders IDs in sorted order.

## Environment

<<< ../../examples/oidc/multiple-providers.env.example

The shared example uses named callback paths and placeholder credentials. Replace all placeholders; keep secrets in a protected environment file. Do not concatenate separate examples with competing provider lists. The supplied Compose stack reads `oidc.env`; see [Compose precedence](../deployment.md#docker-compose-evaluation).

## Helm

<<< ../../examples/oidc/multiple-providers-values.yaml

The corresponding chart keys are `secret.data.oidcClientSecrets.google` and `.entra` in create mode. For existing Secrets or ExternalSecrets the keys are `OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET` and `OPENLICENSD_OIDC_ENTRA_CLIENT_SECRET`. See [deployment](deployment.md#kubernetes-secrets) for complete mode-specific instructions. The chart examples are rendered by `tests/helm-oidc.sh`.

Aliases can be renamed while issuer and subject remain identical, after updating the callback and secret key. A new client registration may yield a different pairwise subject even at the same issuer; never assume ownership transfers. Provider removal preserves identity reservations. Existing sessions remain by default; the optional [provider-disable session policy](security.md#sessions-and-revocation) changes that behavior. Use the [provider transition procedure](provider-transition.md) before disabling a provider.
