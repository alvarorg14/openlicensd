# Transition between identity providers

Changing providers is not the same operation as [migrating historical database identities](migration.md). Finish that migration first. Existing identities retain their original issuer and subject; enabling a new provider does not rewrite them.

```mermaid
flowchart LR
    A[Google only] --> B[Google and Entra enabled]
    B --> C[Users link Entra identities]
    C --> D[Verify account ownership]
    D --> E[Disable Google]
```

1. Keep Google and local recovery available. Enable Entra alongside it with separate credentials and registered callback URLs.
2. Have each user sign in through their existing account and explicitly link and confirm the corresponding Entra identity in **Account security**.
3. Sign in through Entra and verify the same OpenLicensd user UUID, role and resources. Investigate duplicate-account signals rather than assuming matching emails prove ownership.
4. Verify an administrator and the offline recovery procedure. Only then disable Google. Existing Google identities remain reserved, and sessions remain active by default unless the optional provider-disable policy is enabled.

A different OAuth client registration can change pairwise `sub` values even if the issuer stays the same. A changed subject is a different external identity: do not infer ownership or transfer resources. Link deliberately while the old method works, or use the documented administrator recovery and explicitly verified subject provisioning. [Account linking](account-linking.md) and [security](security.md) describe revocation and release.
