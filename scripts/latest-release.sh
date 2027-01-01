#!/usr/bin/env bash
# Usage: latest-release.sh SERIES [EXCLUDED_TAG]
# Prints the highest published release tag of the series, leaving out drafts, pre-releases and
# EXCLUDED_TAG. Prints nothing if there is none. Needs gh.
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }

[ $# -eq 1 ] || [ $# -eq 2 ] || fail "usage: latest-release.sh SERIES [EXCLUDED_TAG]"
series=$1
excluded_tag=${2:-}
scripts=$(cd "$(dirname "$0")" && pwd)

# An unknown series would reject every tag below, and that looks like "no release".
case $series in
  exporter | dashboards) ;;
  *) fail "unknown series: '$series', expected exporter or dashboards" ;;
esac

releases=$(gh release list --exclude-drafts --exclude-pre-releases --limit 100 \
  --json tagName --jq '.[].tagName') || fail "release list: gh could not list the releases"

mapfile -t tags <<<"$releases"
series_tags=()
for tag in "${tags[@]}"; do
  [ "$tag" != "$excluded_tag" ] || continue
  "$scripts/check-release-tag.sh" "$series" "$tag" 2>/dev/null || continue
  series_tags+=("$tag")
done

[ "${#series_tags[@]}" -gt 0 ] || exit 0
printf '%s\n' "${series_tags[@]}" | sort -V | tail -n 1
