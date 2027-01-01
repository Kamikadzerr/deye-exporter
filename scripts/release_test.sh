#!/usr/bin/env bash
# Tests for the release scripts. Needs GNU tar and the Go version of the Dockerfile.
set -euo pipefail

fail() { echo "FAIL: $*" >&2; exit 1; }
expect_success() { local name=$1; shift; "$@" >/dev/null 2>&1 || fail "$name: expected success"; echo "ok $name"; }
expect_failure() {
  local name=$1 message=$2 output; shift 2
  if output=$("$@" 2>&1); then fail "$name: expected failure"; fi
  case $output in *"$message"*) ;; *) fail "$name: failed for another reason: $output" ;; esac
  echo "ok $name"
}
expect_status() {
  local status=$1 name=$2 message=$3 output actual=0; shift 3
  output=$("$@" 2>&1) || actual=$?
  [ "$actual" = "$status" ] || fail "$name: expected exit $status, got $actual"
  case $output in *"$message"*) ;; *) fail "$name: message lacks '$message': $output" ;; esac
  echo "ok $name"
}

repository=$(cd "$(dirname "$0")/.." && pwd)
scripts=$repository/scripts
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

licence_sum=cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30
version=0.0.0-probe.1
other_version=0.0.0-probe.2
commit=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
other_commit=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
build_date=2027-01-01T00:00:00Z

# Licence.

if ! [ -f "$repository/LICENSE" ] ||
  ! echo "$licence_sum  $repository/LICENSE" | sha256sum --check --status; then
  fail "licence_is_unchanged: LICENSE is missing or changed"
fi
echo "ok licence_is_unchanged"

# Release tags.

for tag in 0.1.0 1.2.3 10.20.30 0.2.0-rc.1; do
  expect_success "exporter_accepts_$tag" "$scripts/check-release-tag.sh" exporter "$tag"
done
for tag in v0.1.0 V1.2.3 foo 1 1.2 01.2.3 1.2.3+build 1.2.3- dashboards-1.0.0 ""; do
  expect_status 1 "exporter_rejects_$tag" "release tag:" "$scripts/check-release-tag.sh" exporter "$tag"
done
for tag in dashboards-1.0.0 dashboards-1.1.0-rc.1; do
  expect_success "dashboards_accepts_$tag" "$scripts/check-release-tag.sh" dashboards "$tag"
done
for tag in 1.0.0 dashboards-v1.0.0 dashboards-foo; do
  expect_status 1 "dashboards_rejects_$tag" "release tag:" "$scripts/check-release-tag.sh" dashboards "$tag"
done
expect_status 1 images_series_is_unknown "unknown series" "$scripts/check-release-tag.sh" images 1.0.0

# Builds.

build() {
  "$scripts/build-release.sh" "$version" "$commit" "$build_date" "$1"
}

output=$(build "$work/first" 2>&1) || fail "build_and_verify: the build failed: $output"
output=$("$scripts/verify-release.sh" "$version" "$commit" "$work/first" 2>&1) ||
  fail "build_and_verify: the verification failed: $output"
echo "ok build_and_verify"

output=$(build "$work/second" 2>&1) || fail "rebuild_is_identical: the build failed: $output"
cmp "$work/first/sha256sums.txt" "$work/second/sha256sums.txt" ||
  fail "rebuild_is_identical: the checksums differ"
echo "ok rebuild_is_identical"

# verify-release.sh does not get the build date, so only this case checks main.buildDate.
mapfile -t targets <"$scripts/release-targets.txt"
for target in "${targets[@]}"; do
  mkdir -p "$work/stamped/$target"
  tar -xzf "$work/first/deye-exporter_${version}_$target.tar.gz" -C "$work/stamped/$target"
  grep -q -a -F -- "$build_date" "$work/stamped/$target/deye-exporter" ||
    fail "build_date_is_stamped: the binary of $target does not hold '$build_date'"
done
echo "ok build_date_is_stamped"

mkdir "$work/fake_go"
cat >"$work/fake_go/go" <<'FAKE'
#!/usr/bin/env bash
if [ "$*" = "env GOVERSION" ]; then
  echo go1.0.0
  exit 0
fi
echo "the fake go was asked to: $*" >&2
exit 97
FAKE
chmod 0755 "$work/fake_go/go"
PATH="$work/fake_go:$PATH" expect_failure refuses_other_go "Go version" build "$work/other_go"
if [ -e "$work/other_go" ]; then fail "refuses_other_go: the build wrote to the output directory"; fi

expect_failure refuses_used_directory "not empty" build "$work/first"

# Known defects. Each one starts from a fresh copy of the good release.

copy_release() {
  release=$work/$1
  cp -R "$work/first" "$release"
}

archive_of() {
  echo "$release/deye-exporter_${version}_$1.tar.gz"
}

unpack() {
  staging=$(mktemp -d "$work/staging.XXXXXX")
  tar -xzf "$(archive_of "$1")" -C "$staging"
}

# pack TARGET FILE... packs files of the staging directory as the archive of TARGET.
pack() {
  local target=$1
  shift
  tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="$build_date" \
    -C "$staging" -cf - "$@" | gzip -n >"$(archive_of "$target")"
}

write_checksums() {
  (cd "$release" && sha256sum -- *.tar.gz >sha256sums.txt)
}

expect_rejected() {
  local name=$1 message=$2
  expect_failure "$name" "$message" "$scripts/verify-release.sh" "$version" "$commit" "$release"
}

copy_release changed_archive
printf 'x' >>"$(archive_of linux_arm64)"
expect_rejected changed_archive "checksum:"

copy_release wrong_architecture
unpack linux_amd64
pack linux_arm64 deye-exporter LICENSE
write_checksums
expect_rejected wrong_architecture "build settings:"

copy_release wrong_version
for archive in "$release"/*.tar.gz; do
  mv "$archive" "${archive/_"$version"_/_"$other_version"_}"
done
write_checksums
expect_failure wrong_version "stamp:" "$scripts/verify-release.sh" "$other_version" "$commit" "$release"

copy_release wrong_commit
expect_failure wrong_commit "stamp:" "$scripts/verify-release.sh" "$version" "$other_commit" "$release"

copy_release missing_licence
unpack linux_arm64
pack linux_arm64 deye-exporter
write_checksums
expect_rejected missing_licence "archive contents:"

copy_release missing_target
rm "$(archive_of linux_armv7)"
write_checksums
expect_rejected missing_target "file list:"

copy_release extra_file
echo "notes" >"$release/notes.txt"
expect_rejected extra_file "file list:"

copy_release unlisted_archive
sed -i '/_linux_armv7\.tar\.gz$/d' "$release/sha256sums.txt"
expect_rejected unlisted_archive "checksum: sha256sums.txt does not list"

copy_release changed_licence
unpack linux_arm64
printf 'x' >>"$staging/LICENSE"
pack linux_arm64 deye-exporter LICENSE
write_checksums
expect_rejected changed_licence "archive contents: the LICENSE"

# The fake gh. It ignores --jq and prints what the real command prints after --jq.

mkdir "$work/fake_gh"
cat >"$work/fake_gh/gh" <<'FAKE'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$GH_CALLS"
case "$1 $2" in
  "release view")
    [ "${FAKE_VIEW_FAILS:-no}" = no ] || { echo "error connecting to the fake" >&2; exit 1; }
    [ "${FAKE_RELEASE_EXISTS:-no}" = yes ] || { echo "release not found" >&2; exit 1; }
    case " $* " in *" isDraft "*) printf '%s' "${FAKE_DRAFT:-false}" ;; *) printf '%s' "${FAKE_VIEW:-}" ;; esac ;;
  "release list") [ "${FAKE_LIST_FAILS:-no}" = no ] || exit 1; printf '%s' "${FAKE_RELEASES:-}" ;;
  "release create" | "release edit") case " $* " in *" --notes-file - "*) cat > "$GH_NOTES" ;; esac ;;
esac
FAKE
chmod 0755 "$work/fake_gh/gh"
PATH=$work/fake_gh:$PATH
export GH_CALLS=$work/gh_calls GH_NOTES=$work/gh_notes

reset_calls() {
  : >"$GH_CALLS"
}

# expect_calls NAME LINE... compares the whole list of recorded gh calls.
expect_calls() {
  local name=$1 expected=
  shift
  if [ $# -gt 0 ]; then expected=$(printf '%s\n' "$@"); fi
  [ -f "$GH_CALLS" ] || fail "$name: no list of gh calls"
  [ "$(cat "$GH_CALLS")" = "$expected" ] ||
    fail "$name: expected the gh calls"$'\n'"$expected"$'\n'"but found"$'\n'"$(cat "$GH_CALLS")"
}

# Latest release.

list_call='release list --exclude-drafts --exclude-pre-releases --limit 100 --json tagName --jq .[].tagName'
releases=$'dashboards-1.0.0\n0.9.1\n0.10.0\n0.2.0'

# expect_latest NAME OUTPUT ARGUMENT... compares the output byte for byte.
expect_latest() {
  local name=$1 expected=$2
  shift 2
  reset_calls
  "$scripts/latest-release.sh" "$@" >"$work/latest" 2>/dev/null || fail "$name: expected success"
  printf '%s' "$expected" | cmp -s - "$work/latest" ||
    fail "$name: expected '$expected', got '$(cat "$work/latest")'"
  expect_calls "$name" "$list_call"
  echo "ok $name"
}

FAKE_RELEASES=$releases expect_latest latest_exporter $'0.10.0\n' exporter
FAKE_RELEASES=$releases expect_latest latest_dashboards $'dashboards-1.0.0\n' dashboards
FAKE_RELEASES=$releases expect_latest latest_excluded $'0.9.1\n' exporter 0.10.0
FAKE_RELEASES='' expect_latest latest_none '' exporter

reset_calls
FAKE_LIST_FAILS=yes expect_failure latest_gh_fails "release list:" "$scripts/latest-release.sh" exporter
expect_calls latest_gh_fails "$list_call"

reset_calls
expect_status 1 latest_unknown_series "unknown series" "$scripts/latest-release.sh" images
expect_calls latest_unknown_series

# Publishing an exporter release.

# make_release NAME TAG writes three small archives for TAG and their checksums.
make_release() {
  local tag=$2 target
  release=$work/$1
  mkdir "$release"
  for target in linux_amd64 linux_arm64 linux_armv7; do
    echo "made-up archive for $target" >"$release/deye-exporter_${tag}_$target.tar.gz"
  done
  write_checksums
  files=(
    "$release/deye-exporter_${tag}_linux_amd64.tar.gz"
    "$release/deye-exporter_${tag}_linux_arm64.tar.gz"
    "$release/deye-exporter_${tag}_linux_armv7.tar.gz"
    "$release/sha256sums.txt"
  )
  reset_calls
}

publish() {
  "$scripts/publish-release.sh" "$@"
}

view_call() {
  echo "release view $1 --json assets --jq .assets[].name"
}

draft_call() {
  echo "release view $1 --json isDraft --jq .isDraft"
}

create_call() {
  echo "release create $1 --verify-tag --title $1 --generate-notes"
}

make_release publish_first 0.0.1
expect_success first_release publish 0.0.1 "$release"
expect_calls first_release "$(view_call 0.0.1)" "$list_call" "$(create_call 0.0.1) ${files[*]}"

earlier_releases=$'dashboards-9.0.0\n0.0.1'

make_release publish_later 0.0.2
FAKE_RELEASES=$earlier_releases expect_success later_release publish 0.0.2 "$release"
expect_calls later_release "$(view_call 0.0.2)" "$list_call" \
  "$(create_call 0.0.2) --notes-start-tag 0.0.1 ${files[*]}"

make_release publish_candidate 0.0.2-rc.1
FAKE_RELEASES=$earlier_releases expect_success pre_release publish 0.0.2-rc.1 "$release"
expect_calls pre_release "$(view_call 0.0.2-rc.1)" "$list_call" \
  "$(create_call 0.0.2-rc.1) --notes-start-tag 0.0.1 --prerelease --latest=false ${files[*]}"

make_release publish_rest 0.0.1
present_assets=$'sha256sums.txt\ndeye-exporter_0.0.1_linux_amd64.tar.gz'
output=$(FAKE_RELEASE_EXISTS=yes FAKE_VIEW=$present_assets publish 0.0.1 "$release" 2>&1) ||
  fail "existing_release: expected success: $output"
[ "$output" = $'skipped: sha256sums.txt\nskipped: deye-exporter_0.0.1_linux_amd64.tar.gz' ] ||
  fail "existing_release: unexpected output: $output"
expect_calls existing_release "$(view_call 0.0.1)" \
  "release upload 0.0.1 ${files[1]} ${files[2]}" "$(draft_call 0.0.1)"
echo "ok existing_release"

all_assets=$'deye-exporter_0.0.1_linux_amd64.tar.gz\ndeye-exporter_0.0.1_linux_arm64.tar.gz\ndeye-exporter_0.0.1_linux_armv7.tar.gz\nsha256sums.txt'

make_release publish_complete 0.0.1
FAKE_RELEASE_EXISTS=yes FAKE_VIEW=$all_assets expect_success existing_complete publish 0.0.1 "$release"
expect_calls existing_complete "$(view_call 0.0.1)" "$(draft_call 0.0.1)"

make_release publish_unpublished 0.0.1
FAKE_RELEASE_EXISTS=yes FAKE_VIEW=$all_assets FAKE_DRAFT=true \
  expect_failure existing_draft "is a draft" publish 0.0.1 "$release"
expect_calls existing_draft "$(view_call 0.0.1)" "$(draft_call 0.0.1)"

make_release publish_unreachable 0.0.1
FAKE_VIEW_FAILS=yes expect_failure view_fails "release view:" publish 0.0.1 "$release"
expect_calls view_fails "$(view_call 0.0.1)"

make_release publish_unlisted 0.0.1
FAKE_LIST_FAILS=yes expect_failure publish_list_fails "release list:" publish 0.0.1 "$release"
expect_calls publish_list_fails "$(view_call 0.0.1)" "$list_call"

make_release publish_bad_tag v0.0.1
expect_failure bad_tag "release tag:" publish v0.0.1 "$release"
expect_calls bad_tag

make_release publish_damaged 0.0.1
printf 'x' >>"${files[0]}"
expect_failure damaged_file "checksum:" publish 0.0.1 "$release"
expect_calls damaged_file

make_release publish_other 0.0.1
expect_failure other_version "named for:" publish 0.0.2 "$release"
expect_calls other_version

# README.

mapfile -t targets <"$scripts/release-targets.txt"
for target in "${targets[@]}"; do
  grep -q -F -- "_$target" "$repository/README.md" ||
    fail "readme_names_every_target: README.md does not name _$target"
done
echo "ok readme_names_every_target"

# Workflow.

# The cases compare whole lines after their indentation, so a YAML comment does not count.
# Inside the `tags` block a comment is part of the value, so there it counts.
workflow_lines=$(sed 's/^[[:space:]]*//' "$repository/.github/workflows/ci.yml")

grep -q -x -F -- "flavor: latest=false" <<<"$workflow_lines" ||
  fail "latest_is_not_automatic: ci.yml lacks 'flavor: latest=false'"
echo "ok latest_is_not_automatic"

grep -q -x -F -- "type=raw,value=latest,enable=\${{ github.ref_type == 'tag' && !contains(github.ref_name, '-') }}" <<<"$workflow_lines" ||
  fail "stable_tag_moves_latest: ci.yml does not publish latest from a stable tag"
echo "ok stable_tag_moves_latest"

# The block is every line indented deeper than `tags: |`. A blank line does not end it.
image_tags=$(awk '
  inside && NF && match($0, /[^ ]/) <= indentation { inside = 0 }
  inside && NF { sub(/^ +/, ""); print }
  /^ *tags: \|$/ { inside = 1; indentation = match($0, /[^ ]/) }
' "$repository/.github/workflows/ci.yml")
expected_tags="type=raw,value=latest,enable=\${{ github.ref_type == 'tag' && !contains(github.ref_name, '-') }}
type=ref,event=tag
type=sha,prefix=sha-,format=short"
[ "$image_tags" = "$expected_tags" ] ||
  fail "main_does_not_move_latest: the tags block of ci.yml holds other lines than expected: $image_tags"
echo "ok main_does_not_move_latest"

image_first_line=$(sed -n '/^image:$/{n;p;}' <<<"$workflow_lines")
[ "$image_first_line" = "needs: [test, binaries]" ] ||
  fail "image_waits_for_binaries: the line after 'image:' in ci.yml is '$image_first_line'"
echo "ok image_waits_for_binaries"
