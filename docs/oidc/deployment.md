# Deploy OIDC

Use the [shared provider examples](../../examples/oidc/README.md) with the normal database configuration and a working bootstrap administrator. All client IDs, tenant IDs, origins, password hashes, and secrets in examples are placeholders. Keep real credentials out of Git and shell history.

## Helm

Choose a complete [Google](google.md#helm), [Entra](microsoft-entra-id.md#helm), or [multiple-provider](multiple-providers.md#helm) values file. Pin the chart and image version; supply PostgreSQL and bootstrap values. Use TLS and register the exact externally visible callback. For historical migration, stop old writers and use `strategy.type: Recreate` with HPA and GitOps coordination as described in [migration](migration.md).

## Kubernetes Secrets

With `secret.mode: create`, `secret.data.oidcClientSecret` is the legacy key and `secret.data.oidcClientSecrets.<id>` supplies named providers. For production prefer managed secrets:

```yaml
secret:
  mode: existing
  existingSecret: openlicensd-credentials
```

The referenced Secret must include `OPENLICENSD_DATABASE_PASSWORD`, bootstrap credentials when needed, and either `OPENLICENSD_OIDC_CLIENT_SECRET` for legacy mode or `OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET` and `OPENLICENSD_OIDC_ENTRA_CLIENT_SECRET` for those named providers. Use the actual uppercase IDs. With External Secrets Operator, map each key explicitly:

```yaml
secret:
  mode: externalSecrets
  externalSecrets:
    secretStoreRef:
      name: my-secret-store
      kind: SecretStore
    remoteRefs:
      - secretKey: OPENLICENSD_DATABASE_PASSWORD
        remoteRef: {key: openlicensd/database, property: password}
      - secretKey: OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET
        remoteRef: {key: openlicensd/google, property: client-secret}
      - secretKey: OPENLICENSD_OIDC_ENTRA_CLIENT_SECRET
        remoteRef: {key: openlicensd/entra, property: client-secret}
```

The remote paths and properties are examples; include the bootstrap hash key if needed. Configure the non-secret provider settings separately. Externally managed Secret updates do not automatically trigger the chart checksum rollout: restart pods after updating a rotated client secret. Confirm the provider accepts the new secret before retiring the old one.

## Compose, container, and binary

For Compose, copy one [environment example](../../examples/oidc/README.md) to ignored `oidc.env`, replace placeholders, and run the pinned stack. The stack reads `.env` and `oidc.env` as container env files; explicit Compose `environment` values take precedence. Shell variables used for Compose interpolation are not automatically passed through for arbitrary OIDC provider settings. See [Compose evaluation](../deployment.md#docker-compose-evaluation).

For a standalone container, pass a protected env file with `docker run --env-file /secure/openlicensd.env ...`; for a binary, inject the same variables through your service manager. Supply all required database settings and bootstrap credentials. Do not expose secrets in process arguments or committed files.

## Networking and replicas

Terminate TLS at a trusted proxy, enable secure cookies in production, and register the external callback exactly. Allow the application to reach provider discovery, authorization/token/JWKS endpoints as applicable; check NetworkPolicy, DNS and TLS. PostgreSQL stores encrypted, browser-bound, single-use transactions, so sticky sessions are unnecessary. Cleanup is periodic and replica-safe. Configure shared PostgreSQL rate limits where needed and deploy consistent provider configuration across replicas. An unreachable configured provider currently fails startup; keep recovery access and monitor logs. See [scaling](../scaling.md) and [troubleshooting](troubleshooting.md).
