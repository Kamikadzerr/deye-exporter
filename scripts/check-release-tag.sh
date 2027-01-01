#!/usr/bin/env bash
# Usage: check-release-tag.sh SERIES TAG
# Exits 0 if TAG is a release tag of the series "exporter" or "dashboards".
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }

[ $# -eq 2 ] || fail "usage: check-release-tag.sh SERIES TAG"
series=$1
tag=$2
version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$'

case $series in
  exporter) prefix= ;;
  dashboards) prefix=dashboards- ;;
  *) fail "unknown series: '$series', expected exporter or dashboards" ;;
esac

if [[ $tag != "$prefix"* ]] || ! [[ ${tag#"$prefix"} =~ $version_pattern ]]; then
  fail "release tag: '$tag' is not ${prefix}X.Y.Z or ${prefix}X.Y.Z-suffix"
fi
