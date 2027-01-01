#!/usr/bin/env bash
# Usage: verify-release.sh VERSION COMMIT OUTPUT_DIRECTORY
# Checks the archives that build-release.sh wrote. Needs the Go version of the Dockerfile.
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }

if [ $# -ne 3 ] || [ -z "$1" ] || [ -z "$2" ]; then
  fail "usage: verify-release.sh VERSION COMMIT OUTPUT_DIRECTORY"
fi
version=$1
commit=$2
output_directory=$3
repository=$(cd "$(dirname "$0")/.." && pwd)
go_version=go$(sed -n 's/^ARG GO_VERSION=//p' "$repository/Dockerfile")

mapfile -t targets <"$repository/scripts/release-targets.txt"
[ "${#targets[@]}" -gt 0 ] || fail "file list: release-targets.txt names no target"
archives=()
for target in "${targets[@]}"; do
  archives+=("deye-exporter_${version}_${target}.tar.gz")
done
expected_archives=$(printf '%s\n' "${archives[@]}" | LC_ALL=C sort)

# 1. The directory holds the archives, sha256sums.txt and nothing else.
expected_files=$(printf '%s\n' "${archives[@]}" sha256sums.txt | LC_ALL=C sort)
# shellcheck disable=SC2012 # The names are compared as one list, so a strange name only fails.
actual_files=$(ls -A "$output_directory" | LC_ALL=C sort) ||
  fail "file list: cannot read '$output_directory'"
[ "$actual_files" = "$expected_files" ] ||
  fail "file list: expected"$'\n'"$expected_files"$'\n'"but found"$'\n'"$actual_files"

# 2. The checksums hold, and they cover exactly the archives.
(cd "$output_directory" && sha256sum --check --status --strict sha256sums.txt) ||
  fail "checksum: sha256sums.txt does not match the archives"
listed_archives=$(cut -c 67- "$output_directory/sha256sums.txt" | LC_ALL=C sort)
[ "$listed_archives" = "$expected_archives" ] ||
  fail "checksum: sha256sums.txt does not list exactly the archives"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# 3. Each archive holds the binary and the repository's licence.
expected_contents=$(printf '%s\n' LICENSE deye-exporter)
for target in "${targets[@]}"; do
  archive=deye-exporter_${version}_${target}.tar.gz
  contents=$(tar -tzf "$output_directory/$archive" | LC_ALL=C sort) ||
    fail "archive contents: cannot list $archive"
  [ "$contents" = "$expected_contents" ] ||
    fail "archive contents: $archive holds: ${contents//$'\n'/ }"
  mkdir "$work/$target"
  tar -xzf "$output_directory/$archive" -C "$work/$target" ||
    fail "archive contents: cannot unpack $archive"
  cmp -s "$work/$target/LICENSE" "$repository/LICENSE" ||
    fail "archive contents: the LICENSE in $archive is not the repository's"
done

# 4. Each binary was built for the target in its archive's name, with the release flags.
for target in "${targets[@]}"; do
  settings=$(go version -m "$work/$target/deye-exporter") ||
    fail "build settings: cannot read the binary of $target"
  first_line=${settings%%$'\n'*}
  [ "${first_line##*: }" = "$go_version" ] ||
    fail "build settings: $target was built with ${first_line##*: }, not $go_version"

  goarch=${target#*_}
  wanted_settings=("GOOS=${target%%_*}" CGO_ENABLED=0 -trimpath=true)
  if [ "$goarch" = armv7 ]; then
    wanted_settings+=(GOARCH=arm GOARM=7)
  else
    wanted_settings+=("GOARCH=$goarch")
  fi
  for setting in "${wanted_settings[@]}"; do
    grep -q -x -F -- $'\tbuild\t'"$setting" <<<"$settings" ||
      fail "build settings: the binary of $target lacks $setting"
  done
done

# 5. Each binary holds the version and the commit. The linker ignores a misspelled -X symbol,
# so this is the only check that notices one.
for target in "${targets[@]}"; do
  for stamp in "$version" "$commit"; do
    grep -q -a -F -- "$stamp" "$work/$target/deye-exporter" ||
      fail "stamp: the binary of $target does not hold '$stamp'"
  done
done
