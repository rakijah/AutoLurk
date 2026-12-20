#!/usr/bin/env bash
# Usage: release-changelog.sh <version> <changelog> <notes-out>
set -euo pipefail

version=$1 changelog=$2 notes=$3

if [[ ! $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "::error::Version must be X.Y.Z, got '$version'" >&2
  exit 1
fi

tmp=$(mktemp)
awk -v ver="$version" -v date="$(date -u +%F)" -v notes="$notes" -v outfile="$tmp" '
  /^## \[Unreleased\]/ && !found {
    found = 1; inside = 1
    out = out $0 "\n\n## [" ver "] - " date "\n"
    next
  }
  inside && /^## / { inside = 0 }
  inside { body = body $0 "\n" }
  { out = out $0 "\n" }
  END {
    if (!found) { print "::error::No ## [Unreleased] section" > "/dev/stderr"; exit 1 }
    sub(/^\n+/, "", body); sub(/\n+$/, "", body)
    if (body ~ /^[ \t\n]*$/) { print "::error::## [Unreleased] is empty" > "/dev/stderr"; exit 1 }
    printf "%s\n", body > notes
    printf "%s", out > outfile
  }
' "$changelog"
mv "$tmp" "$changelog"
