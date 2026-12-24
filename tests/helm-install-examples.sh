#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
chart=charts/openlicensd
base=$chart/ci/test-values.yaml

render() {
  helm template openlicensd "$chart" --namespace openlicensd "$@"
}

assert_manifest() {
  local description=$1 expression=$2
  if ! yq eval-all --exit-status "$expression" - > /dev/null <<< "$manifest"; then
    printf 'Helm install example failed: %s\n' "$description" >&2
    exit 1
  fi
}

# The Quickstart and deployment guide configure PostgreSQL and bootstrap admin via --set.
install_flags=(
  --set config.bootstrapAdmin.email=admin@example.com
  --set config.database.host=postgres.example.com
  --set config.database.port=5432
  --set config.database.name=openlicensd
  --set config.database.user=openlicensd
  --set config.database.sslmode=require
)
bootstrap_hash=$(yq '.secret.data.bootstrapAdminPasswordHash' "$base")
manifest=$(render "${install_flags[@]}" \
  --set secret.data.databasePassword=change-me \
  --set "secret.data.bootstrapAdminPasswordHash=$bootstrap_hash")
assert_manifest 'install flags populate the ConfigMap' '
  select(.kind == "ConfigMap") | .data | (
    .OPENLICENSD_BOOTSTRAP_ADMIN_EMAIL == "admin@example.com" and
    .OPENLICENSD_DATABASE_HOST == "postgres.example.com" and
    .OPENLICENSD_DATABASE_PORT == "5432" and
    (.OPENLICENSD_DATABASE_PORT | tag) == "!!str" and
    .OPENLICENSD_DATABASE_NAME == "openlicensd" and
    .OPENLICENSD_DATABASE_USER == "openlicensd" and
    .OPENLICENSD_DATABASE_SSLMODE == "require"
  )'
HELM_CI_BOOTSTRAP_HASH="$bootstrap_hash" assert_manifest 'install flags populate the Secret' '
  select(.kind == "Secret") | .stringData | (
    .OPENLICENSD_DATABASE_PASSWORD == "change-me" and
    .OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH == strenv(HELM_CI_BOOTSTRAP_HASH)
  )'

# The chart README adds these flags to the common database and bootstrap settings.
manifest=$(render "${install_flags[@]}" --set secret.mode=existing \
  --set secret.existingSecret=openlicensd-credentials)
assert_manifest 'existing mode emits neither a Secret nor an ExternalSecret' '
  ([select(.kind == "Secret" or .kind == "ExternalSecret")] | length) == 0'
assert_manifest 'Deployment uses the existing Secret' '
  select(.kind == "Deployment") | (
    ([.spec.template.spec.containers[0].envFrom[].secretRef.name | select(. != null)] | join(",")) == "openlicensd-credentials"
  )'

manifest=$(render "${install_flags[@]}" --set secret.mode=externalSecrets \
  --set secret.externalSecrets.secretStoreRef.name=my-secret-store \
  --set-json 'secret.externalSecrets.remoteRefs=[
    {"secretKey":"OPENLICENSD_DATABASE_PASSWORD","remoteRef":{"key":"openlicensd/database","property":"password"}},
    {"secretKey":"OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH","remoteRef":{"key":"openlicensd/admin","property":"passwordHash"}}
  ]')
assert_manifest 'externalSecrets mode delegates Secret creation to the operator' '
  ([select(.kind == "Secret")] | length) == 0'
assert_manifest 'ExternalSecret uses the expected store and target' '
  select(.kind == "ExternalSecret") | (
    .apiVersion == "external-secrets.io/v1" and
    .spec.secretStoreRef.name == "my-secret-store" and
    .spec.secretStoreRef.kind == "SecretStore" and
    .spec.target.name == "openlicensd-secret"
  )'
assert_manifest 'ExternalSecret maps both required credential keys' '
  select(.kind == "ExternalSecret") | .spec.data | (
    any_c(.secretKey == "OPENLICENSD_DATABASE_PASSWORD" and
          .remoteRef.key == "openlicensd/database" and .remoteRef.property == "password") and
    any_c(.secretKey == "OPENLICENSD_BOOTSTRAP_ADMIN_PASSWORD_HASH" and
          .remoteRef.key == "openlicensd/admin" and .remoteRef.property == "passwordHash")
  )'
assert_manifest 'Deployment uses the ExternalSecret target' '
  select(.kind == "Deployment") | (
    ([.spec.template.spec.containers[0].envFrom[].secretRef.name | select(. != null)] | join(",")) == "openlicensd-secret"
  )'

manifest=$(render -f examples/oidc/google-values.yaml)
assert_manifest 'Google OIDC public settings are in the ConfigMap' '
  select(.kind == "ConfigMap") | .data | (
    .OPENLICENSD_OIDC_ENABLED == "true" and
    .OPENLICENSD_OIDC_PROVIDERS == "google" and
    .OPENLICENSD_OIDC_GOOGLE_ISSUER_URL == "https://accounts.google.com" and
    .OPENLICENSD_OIDC_GOOGLE_CLIENT_ID == "replace-client-id" and
    .OPENLICENSD_OIDC_GOOGLE_REDIRECT_URL == "https://licenses.example.com/api/v1/auth/oidc/google/callback" and
    (has("OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET") | not)
  )'
assert_manifest 'Google OIDC client secret is in the Secret' '
  select(.kind == "Secret") |
  (.stringData.OPENLICENSD_OIDC_GOOGLE_CLIENT_SECRET == "replace-google-client-secret")'

manifest=$(render -f "$base" --set config.oidc.enabled=true \
  --set config.oidc.issuerUrl=https://idp.example \
  --set config.oidc.clientId=ci-client \
  --set config.oidc.redirectUrl=https://licenses.example.com/api/v1/auth/oidc/callback \
  --set secret.data.oidcClientSecret=ci-oidc-secret)
assert_manifest 'legacy OIDC public settings are in the ConfigMap' '
  select(.kind == "ConfigMap") | .data | (
    .OPENLICENSD_OIDC_ENABLED == "true" and
    .OPENLICENSD_OIDC_ISSUER_URL == "https://idp.example" and
    .OPENLICENSD_OIDC_CLIENT_ID == "ci-client" and
    .OPENLICENSD_OIDC_REDIRECT_URL == "https://licenses.example.com/api/v1/auth/oidc/callback" and
    (has("OPENLICENSD_OIDC_CLIENT_SECRET") | not)
  )'
assert_manifest 'legacy OIDC client secret is in the Secret' '
  select(.kind == "Secret") | (.stringData.OPENLICENSD_OIDC_CLIENT_SECRET == "ci-oidc-secret")'

manifest=$(render -f "$base" -f "$chart/ci/harbor-values.yaml")
assert_manifest 'Harbor public settings are in the ConfigMap' '
  select(.kind == "ConfigMap") | .data | (
    .OPENLICENSD_HARBOR_ENABLED == "true" and
    .OPENLICENSD_HARBOR_URL == "https://harbor.example.com" and
    .OPENLICENSD_HARBOR_PROJECTS == "myproject,another-project" and
    .OPENLICENSD_HARBOR_ROBOT_DURATION_DAYS == "1" and
    (has("OPENLICENSD_HARBOR_ADMIN_USERNAME") | not) and
    (has("OPENLICENSD_HARBOR_ADMIN_PASSWORD") | not)
  )'
assert_manifest 'Harbor admin credentials are in the Secret' '
  select(.kind == "Secret") | .stringData | (
    .OPENLICENSD_HARBOR_ADMIN_USERNAME == "admin" and
    .OPENLICENSD_HARBOR_ADMIN_PASSWORD == "ci-harbor-password"
  )'

manifest=$(render -f "$base" -f "$chart/ci/ingress-values.yaml")
assert_manifest 'Ingress routes the documented host and path to the Service with TLS' '
  select(.kind == "Ingress") | .spec | (
    .ingressClassName == "nginx" and
    .rules[0].host == "licenses.example.com" and
    .rules[0].http.paths[0].path == "/" and
    .rules[0].http.paths[0].pathType == "Prefix" and
    .rules[0].http.paths[0].backend.service.name == "openlicensd" and
    .tls[0].secretName == "openlicensd-tls" and
    (.tls[0].hosts | join(",")) == "licenses.example.com"
  )'

printf 'Helm install examples passed\n'
