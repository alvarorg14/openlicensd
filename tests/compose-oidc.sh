#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$root/docker-compose.stack.yml" "$tmp/compose.yaml"
render() { docker compose --project-directory "$tmp" -f "$tmp/compose.yaml" config --format json > "$tmp/rendered.json"; }
check() {
  python3 - "$tmp/rendered.json" "$@" <<'PY'
import json, sys
env = json.load(open(sys.argv[1]))['services']['openlicensd']['environment']
for argument in sys.argv[2:]:
    key, expected = argument.split('=', 1)
    actual = env.get(key)
    assert actual == expected, f'{key}: expected {expected!r}, got {actual!r}'
assert not env.get('OPENLICENSD_OIDC_ISSUER_URL'), 'legacy issuer injected'
PY
}
render
check
cp "$root/examples/oidc/local.env.example" "$tmp/oidc.env"
render
check OPENLICENSD_LOCAL_LOGIN_ENABLED=true OPENLICENSD_OIDC_ENABLED=false
cp "$root/examples/oidc/google.env.example" "$tmp/oidc.env"
render
check OPENLICENSD_OIDC_ENABLED=true OPENLICENSD_OIDC_PROVIDERS=google OPENLICENSD_OIDC_GOOGLE_ISSUER_URL=https://accounts.google.com
cp "$root/examples/oidc/entra.env.example" "$tmp/oidc.env"
render
check OPENLICENSD_OIDC_ENABLED=true OPENLICENSD_OIDC_PROVIDERS=entra OPENLICENSD_OIDC_ENTRA_TYPE=entra
cp "$root/examples/oidc/multiple-providers.env.example" "$tmp/oidc.env"
cat "$root/examples/oidc/legacy-migration.env.example" >> "$tmp/oidc.env"
cat >> "$tmp/oidc.env" <<'EOF2'
OPENLICENSD_OIDC_ENTRA_ROLE_MAPPING_CLAIM=roles
OPENLICENSD_OIDC_ENTRA_ROLE_MAPPING='{"admins":"admin"}'
EOF2
render
check 'OPENLICENSD_OIDC_PROVIDERS=google,entra' 'OPENLICENSD_OIDC_LEGACY_ISSUER=https://accounts.google.com' 'OPENLICENSD_OIDC_ENTRA_ROLE_MAPPING={"admins":"admin"}'
cp "$root/examples/oidc/generic.env.example" "$tmp/oidc.env"
render
check OPENLICENSD_OIDC_PROVIDERS=acme OPENLICENSD_OIDC_ACME_CLIENT_ID=replace-client-id
cat > "$tmp/.env" <<'EOF2'
OPENLICENSD_LOCAL_LOGIN_ENABLED=false
OPENLICENSD_OIDC_ACME_CLIENT_ID=first-value
EOF2
render
check OPENLICENSD_LOCAL_LOGIN_ENABLED=false OPENLICENSD_OIDC_ACME_CLIENT_ID=replace-client-id
rm "$tmp/.env"
cat > "$tmp/oidc.env" <<'EOF2'
OPENLICENSD_OIDC_ENABLED=true
OPENLICENSD_OIDC_ISSUER_URL=https://legacy.example
OPENLICENSD_OIDC_CLIENT_ID=legacy-client
EOF2
render
python3 - "$tmp/rendered.json" <<'PY'
import json, sys
env = json.load(open(sys.argv[1]))['services']['openlicensd']['environment']
assert env['OPENLICENSD_OIDC_ISSUER_URL'] == 'https://legacy.example'
assert env['OPENLICENSD_OIDC_CLIENT_ID'] == 'legacy-client'
PY
printf 'Compose OIDC rendering passed\n'
