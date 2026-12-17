#!/usr/bin/env bash
set -euo pipefail

commit=0123456789abcdef0123456789abcdef01234567
cutoff=2026-09-15T12:00:00Z

version=$(bash .github/scripts/development-version.sh "$commit" "$cutoff" <<'RELEASES'
[
  {"tag_name":"v1.1.0","draft":false,"prerelease":false,"published_at":"2026-09-16T00:00:00Z"},
  {"tag_name":"v1.1.0-rc.1","draft":false,"prerelease":true,"published_at":"2026-09-15T10:00:00Z"},
  {"tag_name":"sdk/go/v2.0.0","draft":false,"prerelease":false,"published_at":"2026-09-15T09:00:00Z"},
  {"tag_name":"v0.9.0","draft":false,"prerelease":false,"published_at":"2026-09-01T10:00:00Z"}
]
[
  {"tag_name":"v1.2.0","draft":true,"prerelease":false,"published_at":null},
  {"tag_name":"v1.0.0","draft":false,"prerelease":false,"published_at":"2026-09-14T18:49:26Z"},
  {"tag_name":"v1.2.0-rc.1","draft":false,"prerelease":false,"published_at":"2026-09-15T11:00:00Z"},
  {"tag_name":"v1.3.0","draft":false,"prerelease":true,"published_at":"2026-09-15T11:30:00Z"}
]
RELEASES
)
if [[ "$version" != "1.0.0-dev.g$commit" ]]; then
  echo "Unexpected development version: $version" >&2
  exit 1
fi

if bash .github/scripts/development-version.sh "$commit" "$cutoff" <<< '[]' 2>/dev/null; then
  echo "Expected version resolution to fail without a published stable server release." >&2
  exit 1
fi

package_dir=$(mktemp -d)
trap 'rm -rf -- "$package_dir"' EXIT
helm package charts/openlicensd --version "$version" --app-version "$version" --destination "$package_dir"
chart="$package_dir/openlicensd-$version.tgz"
metadata=$(helm show chart "$chart")
grep -Fx "version: $version" <<< "$metadata"
grep -Fx "appVersion: $version" <<< "$metadata"

deployment=$(helm template test "$chart" -f charts/openlicensd/ci/test-values.yaml --show-only templates/deployment.yaml)
grep -F "image: \"ghcr.io/alvarorg14/openlicensd:$version\"" <<< "$deployment"
