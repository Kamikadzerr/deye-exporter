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
  expect_status 1 "exporter_rejects_$tag" "release tag" "$scripts/check-release-tag.sh" exporter "$tag"
done
for tag in dashboards-1.0.0 dashboards-1.1.0-rc.1; do
  expect_success "dashboards_accepts_$tag" "$scripts/check-release-tag.sh" dashboards "$tag"
done
for tag in 1.0.0 dashboards-v1.0.0 dashboards-foo; do
  expect_status 1 "dashboards_rejects_$tag" "release tag" "$scripts/check-release-tag.sh" dashboards "$tag"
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
expect_rejected changed_archive "checksum"

copy_release wrong_architecture
unpack linux_amd64
pack linux_arm64 deye-exporter LICENSE
write_checksums
expect_rejected wrong_architecture "build settings"

copy_release wrong_version
for archive in "$release"/*.tar.gz; do
  mv "$archive" "${archive/_"$version"_/_"$other_version"_}"
done
write_checksums
expect_failure wrong_version "stamp" "$scripts/verify-release.sh" "$other_version" "$commit" "$release"

copy_release wrong_commit
expect_failure wrong_commit "stamp" "$scripts/verify-release.sh" "$version" "$other_commit" "$release"

copy_release missing_licence
unpack linux_arm64
pack linux_arm64 deye-exporter
write_checksums
expect_rejected missing_licence "archive contents"

copy_release missing_target
rm "$(archive_of linux_armv7)"
write_checksums
expect_rejected missing_target "file list"

copy_release extra_file
echo "notes" >"$release/notes.txt"
expect_rejected extra_file "file list"
