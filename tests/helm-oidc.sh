#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
chart=charts/openlicensd
base=$chart/ci/test-values.yaml
for values in examples/oidc/*-values.yaml; do
  helm lint "$chart" -f "$values" > /dev/null
  helm template test "$chart" -f "$values" > /dev/null
done
out=$(helm template test "$chart" -f "$base" --set config.oidc.legacyIssuer=https://historical.example --show-only templates/configmap.yaml)
grep -q 'OPENLICENSD_OIDC_ENABLED: "false"' <<< "$out"
grep -q 'OPENLICENSD_OIDC_LEGACY_ISSUER: "https://historical.example"' <<< "$out"
out=$(helm template test "$chart" -f "$base" --set config.oidc.enabled=true --set config.oidc.providers.disabled.enabled=false --show-only templates/secret.yaml)
if grep -q 'OPENLICENSD_OIDC_DISABLED_CLIENT_SECRET' <<< "$out"; then exit 1; fi
values=$chart/ci/oidc-providers-values.yaml
if helm template test "$chart" -f "$base" -f "$values" --set secret.data.oidcClientSecret=obsolete > /dev/null 2>&1; then
  echo 'expected rejection of stale legacy client secret' >&2
  exit 1
fi
helm template test "$chart" -f "$base" -f "$values" --set secret.mode=existing --set secret.existingSecret=existing-secret > /dev/null
out=$(helm template test "$chart" -f "$base" -f "$values" --set secret.mode=externalSecrets --set secret.externalSecrets.secretStoreRef.name=store --set 'secret.externalSecrets.remoteRefs[0].secretKey=OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET' --set 'secret.externalSecrets.remoteRefs[0].remoteRef.key=oidc/google' --show-only templates/externalsecret.yaml)
grep -q 'OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET' <<< "$out"
for id in default login callback provider; do
  if helm template test "$chart" -f "$base" --set config.oidc.enabled=true --set "config.oidc.providers.$id.enabled=false" > /dev/null 2>&1; then
    echo "reserved provider ID $id was accepted" >&2
    exit 1
  fi
done
printf 'Helm OIDC rendering passed\n'
