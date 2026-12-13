# Hosted OIDC release validation

**Release gate: outstanding.** No hosted Google or Microsoft Entra validation results have been recorded for this implementation. Synthetic signed-token tests and local mock-provider tests do not establish hosted-provider interoperability. Complete the applicable checks below using controlled test accounts before approving production readiness; record the release commit, date, tester, provider tenant and configuration without recording tokens, secrets, or personal identifiers.

## Preparation

- [ ] Use an isolated deployment and database with a verified backup, a tested local recovery administrator, HTTPS, and two application replicas. Register exact callback URLs for separate Google and tenant-specific Entra clients.
- [ ] Record the application commit, deployment method and provider configuration, including the client registration used by existing Google users. Keep credentials in a secret manager.
- [ ] Prepare existing migrated administrator and ordinary Google accounts, new accounts, and Entra accounts with known Object IDs, app roles, group membership and Enterprise Application assignments. Record pseudonymous identifiers in a restricted evidence store.

## Google

- [ ] Existing migrated administrator and ordinary user sign in to their original user UUIDs; existing manually assigned roles and resources remain unchanged.
- [ ] A new user is provisioned with the default role. Test authoritative verified administrator email and administrator subject selectors separately.
- [ ] Verify profile claims, logout and subsequent login, multiple browser tabs, and supported fresh reauthentication.
- [ ] Link and explicitly confirm a second identity, then exercise unlinking and revocation as documented. Verify the corresponding sessions and reserved identity behavior.
- [ ] Confirm the published Google configuration and callback examples match the actual registration.

## Microsoft Entra ID

- [ ] Tenant-specific discovery and authorization-code exchange succeed without mandatory Microsoft Graph permissions.
- [ ] A token without `email_verified` succeeds under the documented trusted-issuer policy. Test optional and absent email where the tenant can issue such a token; record any unavailable scenario as unverified.
- [ ] A new ordinary user receives the default role. Independently validate Object ID and subject administrator selectors, application-role mapping and group mapping.
- [ ] Verify Enterprise Application assignment restrictions and rejection by the configured access policy for a user lacking required claims. Existing users retain their locally assigned roles.
- [ ] Exercise supported fresh reauthentication, identity linking and revocation. Verify the provider configuration and callback examples against the registration.
- [ ] Record the outcome for the supported configuration relevant to [issue #356](https://github.com/alvarorg14/openlicensd/issues/356); do not mark hosted validation complete unless the real sign-in succeeds.

## Multiple providers and replicas

- [ ] Google and Entra appear simultaneously and authenticate independently. Provider-specific administrator selectors do not grant privileges through the other provider.
- [ ] An existing Google user links Entra through the explicit confirmation flow. Both identities resolve to the same user UUID, role and resources; local recovery remains usable.
- [ ] Disable one provider and verify it is not advertised, and that session behavior matches the configured provider-disable policy. Confirm revoked identities cannot silently provision another account.
- [ ] Route login, callback and linking requests across different replicas without sticky sessions; verify the browser binding and one-use behavior.

## Evidence and sign-off

Record a pass, failure or explicit not-run reason for each item in a restricted release record. Link sanitized evidence, issue references and remediation for failures. Repeat affected checks on the final release candidate after relevant changes. Until all mandatory Google, Entra and multi-provider checks have passed, hosted interoperability and production readiness remain unverified.
