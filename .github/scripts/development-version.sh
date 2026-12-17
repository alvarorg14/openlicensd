#!/usr/bin/env bash
set -euo pipefail

commit=$1
run_created_at=$2

# Read all pages from the releases API and compare publication dates across them.
if ! stable_tag=$(jq -ers --arg cutoff "$run_created_at" '
  map(.[])
  | map(select(
      .draft == false and .prerelease == false
      and .published_at != null and .published_at <= $cutoff
      and (.tag_name | test("^v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$"))
    ))
  | max_by(.published_at)
  | .tag_name
'); then
  echo "Could not resolve a stable server release published by $run_created_at." >&2
  exit 1
fi

printf '%s-dev.g%s\n' "${stable_tag#v}" "$commit"
