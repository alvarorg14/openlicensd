#!/usr/bin/env bash
set -euo pipefail

reference=$1
# Only the pinned ORAS CLI's manifest-not-found response means the tag is absent.
if descriptor=$(oras manifest fetch --descriptor "$reference" 2>&1); then
  jq -er '.digest | select(test("^sha256:[a-f0-9]{64}$"))' <<< "$descriptor"
elif [[ "$descriptor" != "Error response from registry: failed to find \"${reference}\": ${reference}: not found" ]]; then
  printf '%s\n' "$descriptor" >&2
  exit 1
fi
