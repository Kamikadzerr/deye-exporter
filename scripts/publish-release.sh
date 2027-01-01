#!/usr/bin/env bash
# Usage: publish-release.sh TAG DIRECTORY
# Publishes the files of DIRECTORY as the exporter release TAG. For a release that exists, it
# uploads only the missing files: it never replaces or deletes one. Needs gh and GH_TOKEN.
set -euo pipefail
export LC_ALL=C # The files are listed and uploaded in one order everywhere.

fail() { echo "$*" >&2; exit 1; }

[ $# -eq 2 ] || fail "usage: publish-release.sh TAG DIRECTORY"
tag=$1
directory=$2
scripts=$(cd "$(dirname "$0")" && pwd)

# All checks come before the first gh call.
"$scripts/check-release-tag.sh" exporter "$tag"
for archive in "$directory"/*.tar.gz; do
  [[ ${archive##*/} == "deye-exporter_${tag}_"* ]] ||
    fail "named for: '${archive##*/}' is not an archive of $tag"
done
(cd "$directory" && sha256sum --check --status --strict sha256sums.txt) ||
  fail "checksum: sha256sums.txt in '$directory' does not match the archives"
files=("$directory"/*)

# Only "release not found" means that there is no release. After any other failure it may exist,
# for example as a draft, and "gh release create" must not run.
view_errors=$(mktemp)
trap 'rm -f "$view_errors"' EXIT
release_exists=yes
if ! assets=$(gh release view "$tag" --json assets --jq '.assets[].name' 2>"$view_errors"); then
  grep -q -F -- "release not found" "$view_errors" ||
    fail "release view: gh could not tell whether release $tag exists: $(cat "$view_errors")"
  release_exists=no
fi

if [ "$release_exists" = yes ]; then
  mapfile -t asset_names <<<"$assets"
  for asset_name in "${asset_names[@]}"; do
    [ -z "$asset_name" ] || echo "skipped: $asset_name"
  done

  missing_files=()
  for file in "${files[@]}"; do
    grep -q -x -F -- "${file##*/}" <<<"$assets" || missing_files+=("$file")
  done
  if [ "${#missing_files[@]}" -gt 0 ]; then
    gh release upload "$tag" "${missing_files[@]}"
  fi

  is_draft=$(gh release view "$tag" --json isDraft --jq .isDraft) ||
    fail "draft: gh could not tell whether release $tag is a draft"
  [ "$is_draft" != true ] ||
    fail "draft: release $tag is a draft, and the owner publishes a draft by hand"
  exit 0
fi

previous_tag=$("$scripts/latest-release.sh" exporter "$tag") ||
  fail "release list: cannot find the release before $tag"
create_command=(gh release create "$tag" --verify-tag --title "$tag" --generate-notes)
if [ -n "$previous_tag" ]; then
  create_command+=(--notes-start-tag "$previous_tag")
fi
if [[ $tag == *-* ]]; then
  create_command+=(--prerelease --latest=false)
fi
"${create_command[@]}" "${files[@]}"
