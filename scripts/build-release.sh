#!/usr/bin/env bash
# Usage: build-release.sh VERSION COMMIT BUILD_DATE OUTPUT_DIRECTORY
# Writes one reproducible archive for each line of release-targets.txt, and sha256sums.txt.
# Needs GNU tar and the Go version of the Dockerfile.
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }

[ $# -eq 4 ] || fail "usage: build-release.sh VERSION COMMIT BUILD_DATE OUTPUT_DIRECTORY"
version=$1
commit=$2
build_date=$3
output_directory=$4
repository=$(cd "$(dirname "$0")/.." && pwd)

commit_version_pattern='^sha-[0-9a-f]{7}$'
if ! [[ $version =~ $commit_version_pattern ]] &&
  ! "$repository/scripts/check-release-tag.sh" exporter "$version" 2>/dev/null; then
  fail "version: '$version' is neither X.Y.Z, X.Y.Z-suffix nor sha-<7 hex digits>"
fi

if [ -e "$output_directory" ]; then
  if ! [ -d "$output_directory" ] || [ -n "$(ls -A "$output_directory")" ]; then
    fail "not empty: '$output_directory' exists and is not an empty directory"
  fi
fi

wanted_go_version=go$(sed -n 's/^ARG GO_VERSION=//p' "$repository/Dockerfile")
go_version=$(cd "$repository" && go env GOVERSION)
[ "$go_version" = "$wanted_go_version" ] ||
  fail "Go version: this is $go_version, and the Dockerfile builds with $wanted_go_version"

mkdir -p "$output_directory"
output_directory=$(cd "$output_directory" && pwd)
staging_directory=$(mktemp -d)
trap 'rm -rf "$staging_directory"' EXIT
install -m 0644 "$repository/LICENSE" "$staging_directory/LICENSE"

mapfile -t targets <"$repository/scripts/release-targets.txt"
for target in "${targets[@]}"; do
  goos=${target%%_*}
  goarch=${target#*_}
  goarm=
  if [ "$goarch" = armv7 ]; then
    goarch=arm
    goarm=7
  fi

  (
    cd "$repository"
    CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch GOARM=$goarm go build -trimpath -buildvcs=false \
      -ldflags="-s -w -X main.version=$version -X main.commit=$commit -X main.buildDate=$build_date" \
      -o "$staging_directory/deye-exporter" ./cmd/deye-exporter
  )
  chmod 0755 "$staging_directory/deye-exporter"

  tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="$build_date" \
    -C "$staging_directory" -cf - deye-exporter LICENSE | gzip -n \
    >"$output_directory/deye-exporter_${version}_${target}.tar.gz"
done

(cd "$output_directory" && sha256sum -- *.tar.gz | LC_ALL=C sort -k 2 >sha256sums.txt)
