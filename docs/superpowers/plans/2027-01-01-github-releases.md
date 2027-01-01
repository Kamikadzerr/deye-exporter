# Exporter and Dashboards Releases on GitHub: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An `X.Y.Z` tag publishes an exporter release with binaries and notes. A `dashboards-X.Y.Z` tag publishes a dashboards release with the dashboards and notes. Each dashboards release names the latest exporter version it was tested against, and CI moves that version on every exporter release. The project gets the Apache-2.0 licence.

**Architecture:** Shell scripts in `scripts/` build, verify, check and publish. The workflows only call them. `ci.yml` keeps the exporter: a `binaries` job on every pull request and push, and on a version tag a `release` job, then a check of the newest dashboards release against the new exporter and a job that records the result in that release's notes. A new `dashboards.yml` runs only on `dashboards-*` tags. Nothing is stored in the repository: the tested version lives in the release notes, and CI writes it.

**Tech Stack:** Bash, Go 1.26.5 cross-compilation, GNU tar, `gh` 2.108, GitHub Actions (`upload-artifact@v7`, `download-artifact@v8`), shellcheck, actionlint.

**Spec:** None for releases. The requests are "add release binary and release notes for each release on github", the dashboards change of 2027-01-01, and "also add apache 2 license". The decisions below stand in for a spec. Part B needs `dashboards/` and `internal/dashboards` from `docs/superpowers/plans/2026-12-25-publish-dashboards.md`, which is not built yet. Part A ships without it.

## Decisions

The owner confirmed these on 2027-01-01, with one change: a version tag has no letter before it. The tasks follow from them.

Exporter releases:

1. An exporter release is a pushed tag `X.Y.Z` or `X.Y.Z-rc.N`. A version has no `v` and no other letter before it, by the owner's decision of 2027-01-01. A stable tag moves the image tag `latest`, and a merge to `main` does not (see the note below). The repository has no tag and no release today. The first tag is `0.2.0`. The design of 2026-12-25 wrote it as `v0.2.0`.
2. Targets: `linux_amd64` and `linux_arm64` (the image's platforms) and `linux_armv7` (32-bit Raspberry Pi, which has no image). macOS, Windows and `armv6` are left out. They compile today, and each is one more line in `scripts/release-targets.txt`.
3. **Changed by the licence:** assets are archives, `deye-exporter_<tag>_<target>.tar.gz`, each with the binary and `LICENSE`, plus `sha256sums.txt`. The licence then travels with every binary. The alternative is bare binaries with `LICENSE` as one more asset.
4. Exporter notes are GitHub's generated list of merged pull requests since the previous stable exporter release. The label `metrics-contract` puts changes to metric names, labels or scales in the first group. The label `dashboards` keeps a pull request that changes only dashboards out of these notes.
5. A tag with a hyphen after the version is a pre-release. Only stable exporter releases are "Latest" on GitHub.
6. **Behavior change:** CI starts on a tag that begins with a digit or with `v`. The tag must be a version and must name a commit on `main`. Otherwise CI fails before it pushes the image. Today only `v*` tags start CI, and each one publishes an image, `vtest` included. A tag in the old spelling, such as `v0.2.0`, now fails with a message that names the new form. It does not pass in silence.
7. Release binaries use the Go version that the Dockerfile pins (`ARG GO_VERSION`, now 1.26.5), so the binary and the image come from one toolchain. Tests keep the version from `go.mod`.
8. The `build_date` stamp of a release binary is the commit time in UTC, not the build time. The same tag then gives the same bytes and the same checksums. The image keeps its build time.

The image tag `latest` follows the stable tag that was pushed last, by the owner's decision of 2027-01-01. Before that decision, a merge to `main` moved it. The raw `latest` line of the metadata step is on only for a tag without a hyphen, which is the pre-release rule of `publish-release.sh`. The step also has `flavor: latest=false`. The default of `docker/metadata-action`, `latest=auto`, adds `latest` for every pushed git tag, pre-releases included. The review of Task 3 found that default. Nobody had seen it, because no tag was ever pushed. In the action's source at `v6` (`src/meta.ts`), the `flavor` input controls only that extra tag, and a raw tag is always kept.

Three things follow from the decision:
- `latest` stays where it is until the first stable tag.
- A merge is no longer a release for the deployment, which pulls `latest`.
- "Newest" holds only while versions rise. A tag for an older version, or a rerun of the `image` job of an older stable tag, moves `latest` back to that version.

The `image` job waits for `binaries`, also by the owner's decision of 2027-01-01. No image is pushed unless the archives build and pass their checks.

Licence:

9. `LICENSE` is the unchanged text from apache.org. The plan adds no copyright line and no `NOTICE` file, because both need a name that the owner chooses. The point about `adinetech/deye-prometheus`, which has no licence, stays open with the owner.

Dashboards releases:

10. A dashboards release is a pushed tag `dashboards-X.Y.Z`, with its own workflow. Its assets are the three dashboard files and `LICENSE`. It is never "Latest". This replaces the design's rule of one version for the image and the dashboards: the deployment then names two versions.
11. Each dashboards release has this line in its notes: ``Latest exporter version tested against: `X.Y.Z` ``. At the release it is the highest stable exporter release. With no exporter release, the dashboards release fails: exporter first.
12. On every stable exporter release, CI tests the newest stable dashboards release against the new exporter. If the test passes, CI moves the line to the new version. Pre-releases move nothing, the version never moves down, and older dashboards releases keep their last value.
13. "Tested" means one thing: every `deye_*` metric that the dashboards query exists in that exporter version (`TestQueriesUseMetricsTheExporterHas`). The Grafana import test is not part of it.
14. If the test fails, the exporter release stays published, the line does not move, and the run is red. The alternative is to stop the exporter release, but a renamed metric would then block both sides.
15. The release does not state the oldest exporter that works. Say so if you want that: it needs a search through older releases.
16. Dashboards notes list the commits that changed `dashboards/*.json` since the previous stable dashboards release.

Left out: a `-version` flag, signing and provenance attestation, a CHANGELOG file, `LICENSE` inside the container image, and the licence texts of the linked modules (Apache-2.0, MIT and BSD).

Checked on 2027-01-01:

- All six platforms compile, and two builds with the same inputs are byte-identical (host Go 1.27.5).
- The `tar` command of Task 1 gives byte-identical archives in `golang:1.26.5-bookworm`.
- `grep -a -F` finds the stamp in cross-compiled binaries. The linker accepts a misspelled `-X main.versoin=...` silently and stamps nothing.
- The apache.org text has 11358 bytes. A copy in the Go module cache has 11357 bytes and another checksum.
- The tag filters `[0-9]*` and `v*` do not match `dashboards-1.0.0`.
- `actionlint` passes on all workflow YAML in this plan. The `image` job changes only in its `needs` line and in the `flavor` and `tags` inputs of its metadata step.

## Global Constraints

- Do not push, open a pull request, merge, tag, create a label or publish a release without the owner's command. Tasks 4 and 8 list those steps.
- Work on a branch, not on `main`: `github-releases` for Part A, `dashboards-releases` for Part B.
- The steps of the `image` job stay as they are, with one exception: the `flavor` and `tags` inputs of its metadata step decide what moves `latest` (see the note under the exporter decisions). The job also waits for `binaries`. The top-level `permissions: contents: read` stays. Only jobs that publish get `contents: write`, and those jobs run no Go.
- No change to the exporter's Go code and no new Go dependency. The read-only invariant is untouched.
- Every script starts with `#!/usr/bin/env bash` and `set -euo pipefail`, and is executable (`100755` in `git ls-files -s`). It fails through a `fail` function that prints to stderr and exits 1.
- A test that expects a failure is written `if command; then fail "..."; fi`. A bare `! command` does not stop a script under `set -e`.
- The scripts never replace or delete a release or an asset: no `--clobber`, no `gh release delete`. The only edit of a published release is the one line of decision 11.
- A failed `gh` call must fail the script. It must never look like "no release". There is one exception: if `gh release view` fails and its error output holds `release not found`, the release does not exist. `gh` 2.108 prints exactly that text for a missing release (checked on 2027-01-01). The final review found one case where the text is wrong: `gh` looks for a published release and for a draft at once, and it prints `release not found` when one lookup answers "not found" and the other fails. With a draft and a failed draft lookup, the script then publishes a second release and leaves the draft. Part B closes this before `gh release create` (see its start).
- Every failure message starts with the name of its check, and a test names the message that it expects. A failure for another reason does not pass the test.
- Build flags are the Dockerfile's (`Dockerfile:17-22`) plus `-buildvcs=false`: `CGO_ENABLED=0`, `-trimpath`, `-ldflags="-s -w -X main.version=... -X main.commit=... -X main.buildDate=..."`.
- Run the scripts locally through Docker. The host's Go is 1.27.5 and its `tar` is not GNU tar:
  `docker run --rm -v "$PWD":/src -w /src -v deye-gomod:/go/pkg/mod golang:1.26.5-bookworm scripts/release_test.sh`
- `scripts/release_test.sh` calls no real `git` and no real `gh`.
- Identifiers are spelled out in shell too: `output_directory`, not `out`.
- Tests use made-up values only: version `0.0.0-probe.1`, a commit of forty `a`, date `2027-01-01T00:00:00Z`.
- Commit subjects follow the repository's style, a plain sentence. Messages end with `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.

## Review Focus

1. A tag that is not a version (`v0.2.0` in the old spelling, `1.2`, `1.2.3+build`, `dashboards-v1.0.0`), or a version tag on a commit that is not on `main`. CI must fail before anything is published. Tests: the tag cases in Task 1, and the workflow steps in Tasks 3 and 7.
2. The newest release belongs to the other series. Exporter notes must start at the previous exporter release, and a dashboards release must never become "Latest". Tests: `latest_exporter`, `later_release` in Task 2, and `dashboards_first` in Task 6.
3. A check that sees nothing and passes: an exporter version whose test ignores the directory, or a test name that matches nothing. Test: `check_is_blind` in Task 5.
4. The line in the dashboards notes: text written by hand around it, a body saved on the website with CRLF line ends, a missing or doubled line, an older exporter version, a second run. Tests: the `bump_*` cases in Task 6.
5. A release that exists already, or an asset that is not what its name says: a re-run, a draft made on the website, a wrong architecture, version `dev`, an archive without `LICENSE`, a damaged file. Tests: the known defects in Task 1, and `existing_release`, `damaged_file`, `dashboards_existing` in Tasks 2 and 6.

## File Structure

- Create `LICENSE`: the Apache-2.0 text.
- Create `scripts/release-targets.txt`: the targets, one per line.
- Create `scripts/check-release-tag.sh`: says whether a tag is a version of a series.
- Create `scripts/latest-release.sh`: prints the highest stable release of a series.
- Create `scripts/build-release.sh`: cross-compiles every target, packs the archives, writes `sha256sums.txt`.
- Create `scripts/verify-release.sh`: fails unless a directory holds exactly the expected, correctly built archives.
- Create `scripts/publish-release.sh`: creates the exporter release, or adds the missing assets to an existing one.
- Create `scripts/check-dashboards-against-exporter.sh`: says whether dashboards use only metrics that an exporter tree has.
- Create `scripts/publish-dashboards-release.sh`: creates the dashboards release with its notes.
- Create `scripts/bump-tested-exporter.sh`: moves the tested version in a dashboards release's notes.
- Create `scripts/release_test.sh`: tests for all of the above, with known defects, a fake `gh` and a fake `git`.
- Create `.github/release.yml` and `.github/workflows/dashboards.yml`.
- Modify `.github/workflows/ci.yml`, `.dockerignore`, `README.md`, `CLAUDE.md`, `dashboards/README.md`, one test in `internal/dashboards`, and the two documents of 2026-12-25.

---

## Part A: exporter releases and the licence

### Task 1: The licence, and archives that are built and verified

**Files:**
- Create: `LICENSE`, `scripts/release-targets.txt`, `scripts/check-release-tag.sh`, `scripts/build-release.sh`, `scripts/verify-release.sh`, `scripts/release_test.sh`
- Modify: `README.md` (licence section), `.dockerignore` (add the line `dist/`)

**Interfaces:**
- Produces: `LICENSE`, the file at `https://www.apache.org/licenses/LICENSE-2.0.txt`, unchanged: 11358 bytes, SHA-256 `cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30`.
- Produces: `scripts/release-targets.txt` with the lines `linux_amd64`, `linux_arm64`, `linux_armv7`. A target is `<GOOS>_<GOARCH>`. The name `armv7` means `GOARCH=arm GOARM=7`.
- Produces: `scripts/check-release-tag.sh SERIES TAG`. For the series `exporter`, TAG must match the pattern below, which allows no letter before the version. For the series `dashboards`, TAG must be `dashboards-` followed by a match. If TAG fits, the script exits 0 with no output. Otherwise it exits 1 with a message that holds `release tag` and shows the form `X.Y.Z`. For any other series it exits 1 with `unknown series`.
  `^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$`
- Produces: `scripts/build-release.sh VERSION COMMIT BUILD_DATE OUTPUT_DIRECTORY`. VERSION is an exporter tag or `sha-<7 hex digits>`. It writes `deye-exporter_<VERSION>_<target>.tar.gz` for each target and `sha256sums.txt` (output of `sha256sum`, bare file names, sorted with `LC_ALL=C`). Each archive holds `deye-exporter` (mode 0755) and `LICENSE` (mode 0644).
- Produces: `scripts/verify-release.sh VERSION COMMIT OUTPUT_DIRECTORY`. It exits 0 only if every check in Step 5 holds.
- Produces: `scripts/release_test.sh`. It prints `ok <name>` for each case and exits 1 at the first failure. It writes only under `mktemp -d`.

- [x] **Step 1: Write the failing tests in `scripts/release_test.sh`**

Start with these helpers, then one call per case:

```bash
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
```

Each case below names the message that it expects, in brackets. A failure case with no brackets passes an empty message, which accepts any output.

Licence case `licence_is_unchanged`: the SHA-256 of `LICENSE` is the value above.

Tag cases:
- Series `exporter` accepts `0.1.0`, `1.2.3`, `10.20.30`, `0.2.0-rc.1`.
- Series `exporter` rejects `v0.1.0`, `V1.2.3`, `foo`, `1`, `1.2`, `01.2.3`, `1.2.3+build`, `1.2.3-`, `dashboards-1.0.0` and the empty string [`release tag`].
- Series `dashboards` accepts `dashboards-1.0.0` and `dashboards-1.1.0-rc.1`. It rejects `1.0.0`, `dashboards-v1.0.0` and `dashboards-foo` [`release tag`].
- Series `images` rejects `1.0.0` [`unknown series`].

Build cases:
- `build_and_verify`: build into `$work/first`, then verify. Both succeed.
- `rebuild_is_identical`: build into `$work/second`. `cmp` finds no difference between the two `sha256sums.txt`.
- `build_date_is_stamped`: the binary in each archive of `$work/first` holds the build date of the test build. `verify-release.sh` does not get the date, so this case is the only check of the symbol `main.buildDate`.
- `refuses_other_go`: put a fake `go` first on `PATH` that answers `env GOVERSION` with `go1.0.0`. The build fails [`Go version`] and writes no file.
- `refuses_used_directory`: build into `$work/first` again. It fails [`not empty`].

Known defects. Each starts from a fresh copy of `$work/first` and must make verify fail with the message of one check. A case that changes an archive's content packs it again with the `tar` command of Step 4 and writes `sha256sums.txt` again:
- `changed_archive`: append one byte to the `linux_arm64` archive, and leave `sha256sums.txt` as it is [`checksum`].
- `wrong_architecture`: the `linux_arm64` archive holds the `linux_amd64` binary [`build settings`].
- `wrong_version`: rename every archive to `0.0.0-probe.2`, and verify with `0.0.0-probe.2` [`stamp`].
- `wrong_commit`: verify with a commit of forty `b` [`stamp`].
- `missing_licence`: the `linux_arm64` archive holds only the binary [`archive contents`].
- `missing_target`: delete the `linux_armv7` archive and its line in `sha256sums.txt` [`file list`].
- `extra_file`: add `notes.txt` [`file list`].
- `unlisted_archive`: delete only the `linux_armv7` line in `sha256sums.txt`, and keep the archive [`checksum: sha256sums.txt does not list`].
- `changed_licence`: the `linux_arm64` archive holds a `LICENSE` with one more byte [`archive contents: the LICENSE`].

Each of these cases expects the name of the check with its colon, such as `checksum:`. The bare name also matches a message of another check that only mentions the word.

- [x] **Step 2: Run the tests to see them fail**

Run: the Docker command from Global Constraints.
Expected: `FAIL: licence_is_unchanged`.

- [x] **Step 3: Add the licence**

Download `https://www.apache.org/licenses/LICENSE-2.0.txt` to `LICENSE` and change no byte. Add a `## License` section to `README.md`, before `## Source acknowledgements`: the project is under Apache-2.0, with a link to `LICENSE`. Keep the acknowledgements as they are.

Run the tests. Expected: `ok licence_is_unchanged`, then a `FAIL` because `scripts/check-release-tag.sh` does not exist.

```bash
git add LICENSE README.md scripts/release_test.sh
git commit -m "License the project under Apache-2.0"
```

- [x] **Step 4: Write `scripts/release-targets.txt`, `scripts/check-release-tag.sh` and `scripts/build-release.sh`**

Before it compiles, `build-release.sh` fails in three cases:
- VERSION is neither an exporter tag nor `sha-<7 hex digits>` [`version`].
- OUTPUT_DIRECTORY exists and is not empty [`not empty`].
- `go env GOVERSION` is not `go` followed by the value of `ARG GO_VERSION=` in the Dockerfile [`Go version`].

The build line and the packing line for each target:

```bash
CGO_ENABLED=0 GOOS=... GOARCH=... GOARM=... go build -trimpath -buildvcs=false \
  -ldflags="-s -w -X main.version=$version -X main.commit=$commit -X main.buildDate=$build_date" \
  -o "$staging_directory/deye-exporter" ./cmd/deye-exporter

tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="$build_date" \
  -C "$staging_directory" -cf - deye-exporter LICENSE | gzip -n \
  > "$output_directory/deye-exporter_${version}_${target}.tar.gz"
```

- [x] **Step 5: Write `scripts/verify-release.sh`**

It makes five checks, in this order. The name in brackets starts the failure message:
1. [`file list`] The directory holds one archive for each line of `scripts/release-targets.txt`, `sha256sums.txt`, and nothing else.
2. [`checksum`] `sha256sum -c sha256sums.txt` passes, and the file lists exactly those archives.
3. [`archive contents`] Each archive holds exactly `deye-exporter` and `LICENSE`, and that `LICENSE` equals the repository's.
4. [`build settings`] For each binary, `go version -m` reports what the archive's name says: `GOOS`, `GOARCH` and, for `armv7`, `GOARM`. It also reports `CGO_ENABLED=0`, `-trimpath=true` and the Go version of the Dockerfile.
5. [`stamp`] Each binary holds VERSION and COMMIT as bytes (`grep -q -a -F -- "$version"`). This is the only check that catches a misspelled `-X` symbol. A short version such as `1.0.1` can also match a module version inside the binary. The probe version and the `sha-` versions are unique, and they go through the same build line, so the tests and every pull request prove the symbol names.

- [x] **Step 6: Run the tests to see them pass**

Run: the Docker command.
Expected: an `ok` line for every case of Step 1, and exit status 0.

- [x] **Step 7: Prove the stamp check with a defect that the linker accepts**

In `scripts/build-release.sh`, change `main.version` to `main.versoin`. Run the tests.
Expected: `FAIL` in `build_and_verify`, at the verify call, with the message `stamp`.
Change it back and run the tests again. Expected: exit status 0.

- [x] **Step 8: Lint and commit**

Run: `shellcheck scripts/*.sh`. Expected: no output.

```bash
git add scripts .dockerignore
git commit -m "Build the release archives with a script and verify what it built"
```

### Task 2: Publish the exporter release and group its notes

**Files:**
- Create: `scripts/latest-release.sh`, `scripts/publish-release.sh`, `.github/release.yml`
- Modify: `scripts/release_test.sh`

**Interfaces:**
- Consumes: `scripts/check-release-tag.sh SERIES TAG` and the directory layout of Task 1.
- Produces: `scripts/latest-release.sh SERIES [EXCLUDED_TAG]`. It runs `gh release list --exclude-drafts --exclude-pre-releases --limit 100 --json tagName --jq '.[].tagName'`. It keeps the tags that `check-release-tag.sh SERIES` accepts, drops EXCLUDED_TAG, and prints the highest one in version order (`sort -V`). With no such tag it prints nothing and exits 0.
- Produces: `scripts/publish-release.sh TAG DIRECTORY`. It reads `GH_TOKEN` through `gh`. Behavior, in order:
  1. Make three checks before any `gh` call, and fail if one does not hold: TAG is an exporter tag [`release tag`], every archive in DIRECTORY is named `deye-exporter_<TAG>_*` [`named for`], and `sha256sum -c sha256sums.txt` passes [`checksum`].
  2. Run `gh release view TAG --json assets --jq '.assets[].name'`. If it succeeds, the release exists. Print each file name that it printed as skipped. If files are missing, upload them in one `gh release upload TAG <files>` call. Then run `gh release view TAG --json isDraft --jq .isDraft`. If it prints `true`, fail [`draft`]: the owner publishes a draft by hand. Otherwise stop with exit status 0. If the first view fails and its error output holds `release not found`, there is no release: go to step 3. If it fails in any other way, fail [`release view`] and make no other call.
  3. With no release, run `gh release create TAG --verify-tag --title TAG --generate-notes`, with these additions in this order:
     - If `scripts/latest-release.sh exporter TAG` prints a tag: `--notes-start-tag <tag>`.
     - If TAG has a hyphen: `--prerelease --latest=false`.
     - Every file in DIRECTORY.

- [x] **Step 1: Write the failing tests**

The tests put this fake first on `PATH` as `gh`. It ignores `--jq` and prints what the real command prints after `--jq`. Tasks 2 and 6 use the same fake:

```bash
printf '%s\n' "$*" >> "$GH_CALLS"
case "$1 $2" in
  "release view")
    [ "${FAKE_VIEW_FAILS:-no}" = no ] || { echo "error connecting to the fake" >&2; exit 1; }
    [ "${FAKE_RELEASE_EXISTS:-no}" = yes ] || { echo "release not found" >&2; exit 1; }
    case " $* " in *" isDraft "*) printf '%s' "${FAKE_DRAFT:-false}" ;; *) printf '%s' "${FAKE_VIEW:-}" ;; esac ;;
  "release list") [ "${FAKE_LIST_FAILS:-no}" = no ] || exit 1; printf '%s' "${FAKE_RELEASES:-}" ;;
  "release create" | "release edit") case " $* " in *" --notes-file - "*) cat > "$GH_NOTES" ;; esac ;;
esac
```

Cases for `latest-release.sh`, with `FAKE_RELEASES` holding `dashboards-1.0.0`, `0.9.1`, `0.10.0`, `0.2.0`, one per line:
- `latest_exporter`: series `exporter` prints `0.10.0`.
- `latest_dashboards`: series `dashboards` prints `dashboards-1.0.0`.
- `latest_excluded`: series `exporter` without `0.10.0` prints `0.9.1`.
- `latest_none`: an empty list prints nothing, with exit status 0.
- `latest_gh_fails`: `FAKE_LIST_FAILS=yes` gives a non-zero exit status.

Cases for `publish-release.sh`. Each makes its own directory of three small archives named for its tag, with a true `sha256sums.txt`. It compares the whole of `$GH_CALLS` with the expected lines:
- `first_release`: tag `0.0.1`. Calls: the view, the list, then `release create 0.0.1 --verify-tag --title 0.0.1 --generate-notes` and the four files.
- `later_release`: tag `0.0.2`, and `FAKE_RELEASES` holds `dashboards-9.0.0` and `0.0.1`. The create call gains `--notes-start-tag 0.0.1`.
- `pre_release`: tag `0.0.2-rc.1`, same list. The create call gains `--notes-start-tag 0.0.1 --prerelease --latest=false`.
- `existing_release`: `FAKE_RELEASE_EXISTS=yes`, and `FAKE_VIEW` names `sha256sums.txt` and the `linux_amd64` archive. Calls: the view, one `release upload 0.0.1` with the two other archives, then the draft view.
- `existing_complete`: all four names in `FAKE_VIEW`. Calls: the two views only.
- `existing_draft`: as `existing_complete`, with `FAKE_DRAFT=true`. The script fails [`draft`].
- `view_fails`: `FAKE_VIEW_FAILS=yes`. The script fails [`release view`]. Calls: the view only, so no release is created on a failure that is not "release not found".
- `bad_tag` (`v0.0.1`) [`release tag`], `damaged_file` (one byte appended) [`checksum`], `other_version` (directory for `0.0.1`, tag `0.0.2`) [`named for`]: the script fails and `$GH_CALLS` is empty.

- [x] **Step 2: Run the tests to see them fail**

Run: the Docker command.
Expected: the cases of Task 1 pass, then `FAIL: latest_exporter`.

- [x] **Step 3: Write `scripts/latest-release.sh` and `scripts/publish-release.sh`**

- [x] **Step 4: Run the tests to see them pass**

Run: the Docker command.
Expected: an `ok` line for every case of Tasks 1 and 2, and exit status 0.

- [x] **Step 5: Write `.github/release.yml`**

```yaml
changelog:
  exclude:
    labels:
      - dashboards
  categories:
    - title: Changes to metric names, labels or scales (check dashboards and alerts)
      labels:
        - metrics-contract
    - title: New
      labels:
        - enhancement
    - title: Fixes
      labels:
        - bug
    - title: Documentation
      labels:
        - documentation
    - title: Other changes
      labels:
        - "*"
```

Run: `ruby -e 'require "yaml"; puts YAML.load_file(".github/release.yml")["changelog"]["categories"].map { |category| category["title"] }'`
Expected: the five titles, in this order.

- [x] **Step 6: Lint and commit**

Run: `shellcheck scripts/*.sh`. Expected: no output.

```bash
git add scripts .github/release.yml
git commit -m "Publish an exporter release from a tag and group its notes by label"
```

### Task 3: Run it in CI and document it

**Files:**
- Modify: `.github/workflows/ci.yml`, `README.md`, `CLAUDE.md`, `scripts/release_test.sh`, and the tag spelling in `docs/superpowers/specs/2026-12-25-adapt-to-inverter-settings-design.md` (line 140) and `docs/superpowers/plans/2026-12-25-publish-dashboards.md` (Task 6)

**Interfaces:**
- Consumes: the scripts of Tasks 1 and 2, with the arguments given there.
- Produces: the workflow artifact `binaries` (the three archives and `sha256sums.txt`), and the jobs `binaries` and `release`.

- [x] **Step 1: Write the failing test**

Add the case `readme_names_every_target` to `scripts/release_test.sh`. For each line of `scripts/release-targets.txt`, `README.md` must contain `_<target>`.
Run the tests. Expected: `FAIL: readme_names_every_target`.

Add four cases that read `.github/workflows/ci.yml`. Each looks at whole lines, after their indentation, so a line in a comment does not count:
- `latest_is_not_automatic`: the file has the line `flavor: latest=false`.
- `stable_tag_moves_latest`: the file has the line `type=raw,value=latest,enable=${{ github.ref_type == 'tag' && !contains(github.ref_name, '-') }}`.
- `main_does_not_move_latest`: the `tags` block of the metadata step holds exactly three lines: the raw `latest` line above, `type=ref,event=tag` and `type=sha,prefix=sha-,format=short`. Any other line fails the case, so a second line that adds `latest` cannot pass in another spelling.
- `image_waits_for_binaries`: the line after `image:` is `needs: [test, binaries]`. The line in another job does not count.

Run the tests. Expected: the first of these cases fails, because the workflow is not changed yet.

- [x] **Step 2: Start CI on the new tags, and check the tag in the `test` job**

Replace the `tags` line under `on.push`:

```yaml
    # A version tag has no letter before it. `v*` stays in the filter, so that a tag
    # in the old spelling fails in `test` with a message and does not pass in silence.
    tags: ["[0-9]*", "v*"]
```

In the `test` job, replace the checkout step and add one step after it:

```yaml
      - uses: actions/checkout@v7
        with:
          # A tag build needs main's history for the check below. Keep the quotes:
          # a bare 0 is false in an expression, so `tag && 0 || 1` is always 1.
          fetch-depth: ${{ github.ref_type == 'tag' && '0' || '1' }}

      - name: Check the release tag
        if: github.ref_type == 'tag'
        run: |
          scripts/check-release-tag.sh exporter "$GITHUB_REF_NAME"
          if ! git merge-base --is-ancestor HEAD origin/main; then
            echo "tag $GITHUB_REF_NAME is not on main" >&2
            exit 1
          fi
```

- [x] **Step 3: Add the `binaries` and `release` jobs after `image`**

```yaml
  binaries:
    needs: test
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7

      # The binaries use the Go version that builds the image, not the one in go.mod.
      - name: Go version from the Dockerfile
        id: go
        run: echo "version=$(sed -n 's/^ARG GO_VERSION=//p' Dockerfile)" >> "$GITHUB_OUTPUT"

      - uses: actions/setup-go@v7
        with:
          go-version: ${{ steps.go.outputs.version }}

      # A tag names a commit of main, which was linted on its way there. The runner's
      # shellcheck changes with its image, and a new warning must not block a tag:
      # a tag cannot be corrected, only followed by a new version.
      - name: Lint the release scripts
        if: github.ref_type != 'tag'
        run: shellcheck scripts/*.sh

      - name: Test the release scripts
        run: scripts/release_test.sh

      - name: Build and verify
        run: |
          if [ "$GITHUB_REF_TYPE" = "tag" ]; then
            version=$GITHUB_REF_NAME
          else
            version=sha-${GITHUB_SHA::7}
          fi
          build_date=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)
          scripts/build-release.sh "$version" "$GITHUB_SHA" "$build_date" dist
          scripts/verify-release.sh "$version" "$GITHUB_SHA" dist

      - uses: actions/upload-artifact@v7
        with:
          name: binaries
          path: dist/
          if-no-files-found: error

  # This job can write to the repository and builds nothing: it publishes what
  # `binaries` built and verified, and only after the image is pushed.
  release:
    if: github.ref_type == 'tag'
    needs: [image, binaries]
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - uses: actions/checkout@v7

      - uses: actions/download-artifact@v8
        with:
          name: binaries
          path: dist

      - name: Publish the release
        env:
          GH_TOKEN: ${{ github.token }}
        run: scripts/publish-release.sh "$GITHUB_REF_NAME" dist
```

In the `image` job, change three things. It waits for `binaries`:

```yaml
    needs: [test, binaries]
```

Its metadata step gets one input between `images` and `tags`, and another first line in `tags`:

```yaml
          # Without this input the action adds `latest` for every pushed tag,
          # pre-releases included.
          flavor: latest=false
          # `latest` follows the stable tag that was pushed last. A tag with a hyphen is a
          # pre-release, and a push to main publishes only `sha-<short>`.
          tags: |
            type=raw,value=latest,enable=${{ github.ref_type == 'tag' && !contains(github.ref_name, '-') }}
            type=ref,event=tag
            type=sha,prefix=sha-,format=short
```

Run: `actionlint .github/workflows/ci.yml`. Expected: no output.
Run: `git diff main -- .github/workflows/ci.yml`. Expected: inside the `image` job, only the `needs` line, the `flavor` input, the raw `latest` line and their comments differ.

- [x] **Step 4: Add a `## Releases` section to `README.md`, after `## Published images`**

The section says, in this order:
- An exporter release is a tag `X.Y.Z`, with no `v` before the version. Its page on GitHub holds `deye-exporter_<tag>_linux_amd64.tar.gz`, `_linux_arm64.tar.gz`, `_linux_armv7.tar.gz` and `sha256sums.txt`. The image has the same tag.
- How to download one archive and `sha256sums.txt` with `curl -fLO`, check it with `sha256sum -c --ignore-missing sha256sums.txt`, and unpack it. Without `-f`, `curl` saves an error page under the archive's name.
- `deye_exporter_build_info` carries the tag. Its `build_date` is the commit time, so a build can be repeated.
- How the notes are made, and what the labels `metrics-contract` and `dashboards` do. The first release has no earlier stable release, so GitHub chooses where its notes start.
- Cutting a release, as numbered steps: merge to `main`, tag a commit on `main`, push the tag. CI then tests, pushes the image and publishes the release. The tag check is part of the tagged commit. So the tag step says: tag only a commit that holds this workflow, because an older commit runs the workflow that it holds.
- A tag with a hyphen is a pre-release. It also pushes the image tag of its name. It moves neither the image tag `latest` nor the release that GitHub marks "Latest".
- A cancelled run can leave a draft release. A rerun then uploads the missing files and fails until the owner publishes the draft on GitHub.
- The last step of "Cutting a release" says that a stable tag also moves the image tag `latest`. Two sentences after the steps say: tag versions in rising order, because `latest` follows the stable tag that was pushed last, and a tag for an older version moves it back; and wait for the run of one stable tag before pushing the next, because two runs at once race for `latest`.

Also change `## Published images`: its first sentence names the archives that CI builds on every pull request, and its table and text write the tag as `X.Y.Z`, not `vX.Y.Z`. The table has three rows. A push to `main` pushes `sha-<short commit>`. A tag `X.Y.Z` pushes `X.Y.Z`, `latest` and `sha-<short commit>`. A pre-release tag pushes its name and `sha-<short commit>`. The text under the table says that `latest` is the stable release that was tagged last, that a merge to `main` and a pre-release do not move it, and that the image is built only after the archives pass their checks.

In the two documents of 2026-12-25, write `0.2.0` where they say `v0.2.0`.

- [x] **Step 5: Update `CLAUDE.md`, section "CI and published images"**

Say four jobs, not two, and write the tag as `X.Y.Z` where the section says `v*`. The first paragraph says that `image` needs `test` and `binaries`, that a push to `main` pushes `sha-<short>`, and that a version tag pushes the tag name and `sha-<short>`, and `latest` too if the tag has no hyphen. The paragraph after the rules says that a stable tag moves `latest` on a public image that the deployment pulls, so a stable tag is the release, and a merge to `main` pushes only `sha-<short>`. Add these rules in the section's own style:
- A job that publishes has `contents: write` and builds nothing.
- The scripts never replace or delete a release or an asset.
- A version tag has no letter before it: `0.2.0`, not `v0.2.0`. The image tag and `deye_exporter_build_info` carry the same text.
- A tag must be a version on `main`. Otherwise `test` fails, before the image push. This holds only for a commit that has this workflow: a commit older than the merge runs the old one, where a `v` tag pushes the image and moves `latest`, and a tag without a letter starts no run.
- The binaries follow `ARG GO_VERSION` in the Dockerfile. Change it there, and both the image and the binaries move.
- The stamp is checked by searching the binary, because the linker ignores a misspelled `-X` symbol. `verify-release.sh` searches for the version and the commit, and `scripts/release_test.sh` for the build date.
- `binaries` runs `scripts/release_test.sh` on the runner. `ubuntu-latest` is Ubuntu 26.04 today, and the base image of that release has uutils coreutils, not GNU coreutils. The Docker image for local runs is Debian with GNU coreutils. A script can pass in one and fail in the other, so the run on a pull request is the real check.
- `binaries` lints the scripts on a branch and a pull request, not on a tag. A newer shellcheck on the runner must not block a tag whose commit was linted on its way to `main`.
- A new target is one line in `scripts/release-targets.txt` and one name in the README.
- `latest` follows the stable tag that was pushed last. The raw `latest` line is on only for a tag without a hyphen. `flavor: latest=false` stays, because the action otherwise adds `latest` for every pushed tag, pre-releases included. A tag for an older version, or a rerun of the `image` job of an older stable tag, moves `latest` back. `scripts/release_test.sh` fails if one of these lines changes.
- `image` needs `binaries`, so no image is pushed unless the archives build and pass their checks.

- [x] **Step 6: Run everything and commit**

Run: the Docker command. Expected: an `ok` line for every case, and exit status 0.
Run: the `go vet` and `go test -race` command from `CLAUDE.md`. Expected: pass, as before.

```bash
git add .github/workflows/ci.yml README.md CLAUDE.md scripts/release_test.sh
git commit -m "Build the archives on every push and publish a GitHub Release for each version tag"
```

### Task 4: The first exporter release (each step needs the owner's command)

- [ ] **Step 1: Push the branch and open a pull request**

Expected on its run: `test`, `image` and `binaries` succeed, and `release` is skipped. `gh run download <run-id> -n binaries` gives four files, and `sha256sum -c sha256sums.txt` passes on them.

- [ ] **Step 2: Preview the notes**

Run: `gh api repos/Kamikadzerr/deye-exporter/releases/generate-notes -f tag_name=0.2.0 -f target_commitish=github-releases --jq .body`
This call creates nothing. Expected: pull requests #1 to #4 under "Other changes". If the text has no group title, GitHub read the groups from `main`. In that case, repeat this step after the merge.

- [ ] **Step 3: Decide the labels**

If the owner agrees, create `metrics-contract` and `dashboards` with `gh label create`, and choose which merged pull requests get `metrics-contract`. #2 and #4 changed scales, and #3 added series.

Also decide a tag ruleset for `[0-9]*` and `v*`: restrict who creates such a tag, and forbid its update and deletion. The scripts cannot stop two things that it stops. One is a tag on a commit older than this merge, which runs the old workflow. The other is a tag that is moved after its release.

- [ ] **Step 4: Merge**

A merge no longer moves the `latest` image. Before the merge, note its digest: `docker buildx imagetools inspect kamikadzerr/deye-exporter:latest`.
Expected afterwards:
- `gh repo view --json licenseInfo --jq .licenseInfo.spdxId` prints `Apache-2.0`.
- When the `image` job of the run on `main` has finished, the image tag `sha-<short commit>` of the merge commit exists, and `latest` shows the digest from before the merge.

- [ ] **Step 5: Rehearse with a pre-release**

Warning: this step publishes the image tag `0.2.0-rc.1` on Docker Hub and a public pre-release on GitHub. Removing them later is a separate decision.

Before the push, check that no run on `main` is still in progress. The digest of `latest` is the one from Step 4.

Run: `git fetch origin && git tag 0.2.0-rc.1 origin/main && git push origin 0.2.0-rc.1`
Expected:
- The `imagetools inspect` command of Step 4 shows the same digest for `latest`. A pre-release does not move it.
- The digest of `sha-<short commit>` changes, because the tag run pushes that image tag again with the version in its stamp. The old workflow did the same, so this is not a fault.
- `gh release view 0.2.0-rc.1 --json isPrerelease,isDraft,assets` shows a pre-release that is not a draft, with four assets.
- `gh release list` does not mark it "Latest".
- A downloaded archive passes `sha256sum -c --ignore-missing sha256sums.txt` and holds the binary and `LICENSE`.

- [ ] **Step 6: Re-run the `release` job of that run**

Expected: the job succeeds, its log names four skipped assets, and the release is unchanged.

- [ ] **Step 7: Publish the first release**

Before the push, repeat the call of Step 2 with `-f target_commitish=main`. The pre-release exists now. With no stable release the script passes no start tag, so GitHub chooses the range, and it is not known whether GitHub starts at the pre-release. If the text lists no pull request, publish the release, and then copy the list from the notes of the pre-release into it on the website.

The owner chooses the number. `0.2.0` is the proposal. Push the tag.
Expected: a release marked "Latest", with four assets and the grouped notes, and the same tag on Docker Hub. The image tags `latest` and `0.2.0` show the same digest. This is the first time that `latest` moves.

### Known gaps after Part A

The reviews of 2027-01-01 left these open on purpose. None changes what a release holds. The start of Part B lists the ones that Part B must close.

- `scripts/verify-release.sh` has no test for its Go version, `CGO_ENABLED` and `-trimpath` checks. Each test needs one more Go build with other flags.
- The comment above the stamp check in `scripts/verify-release.sh` says that it is the only check of a misspelled `-X` symbol. That is true for the version and the commit. The case `build_date_is_stamped` checks the build date.
- `scripts/build-release.sh` accepts an empty COMMIT or BUILD_DATE. CI takes both from git.
- The archive modes `0755` and `0644` are set, and no test reads them back.
- `scripts/publish-release.sh` uploads every file of its directory, also one that `sha256sums.txt` does not list. In CI, `verify-release.sh` has rejected such a file before.
- A failed `gh release upload` or `gh release create` stops the script with the text of `gh`, which does not start with the name of a check. No test covers a failed upload or a failed draft view.
- A backport release gets the notes range of the highest stable release, not of the highest one below it. GitHub may also mark it "Latest".
- `latest` follows the stable tag that was pushed last, not the highest version. A tag for an older version, or a rerun of the `image` job of an older stable tag, moves `latest` back. A check against the tags of the remote would close this.
- Two stable tags that are pushed close together race for `latest`. Each tag has its own run, and `latest` goes to the `image` job that finishes last. Wait for one run before the next stable tag.
- Until the first stable tag, `latest` is still the last build of `main` from before this merge.
- No test reads the `tags` input of the step "Build and push". A `latest` that is added there passes the workflow cases.
- The comment above the workflow cases in `scripts/release_test.sh` says that a YAML comment does not count. A comment line between `image:` and its `needs` line fails the case `image_waits_for_binaries`.
- A tag run pushes the image tag `sha-<short commit>` again, with the version in its stamp. The old workflow did the same.
- `CLAUDE.md` says that a new target is one line. That holds for a plain `os_arch` name. `armv6` needs code in two scripts.
- The case `readme_names_every_target` finds a target name anywhere in the README, also inside a longer word.

---

## Part B: dashboards releases

Start Part B only when Tasks 1 to 5 of `2026-12-25-publish-dashboards.md` are merged. Part B needs `dashboards/*.json`, `dashboards/README.md` and `TestQueriesUseMetricsTheExporterHas` from that plan. In that plan's Task 4, skip the `LICENSE` file, because Task 1 here adds it.

The final review of Part A (2027-01-01) left four things for Part B. Do the first three before Task 6:
- `scripts/latest-release.sh` skips a tag on every failure of `check-release-tag.sh`. Skip only on exit status 1, and fail on any other. In Part B an empty answer means "no dashboards release yet", so a hidden failure would skip the check and the bump in silence.
- `release not found` can hide a draft (see Global Constraints). Before `gh release create`, in both publish scripts, fail if a release list that includes drafts holds the tag.
- Both publish scripts skip an existing asset by its name only. Compare the `digest` that `gh release view --json assets` gives with the local file, and fail without replacing the asset when they differ.
- `ubuntu-latest` is Ubuntu 26.04 today, and the base image of that release has uutils coreutils, not GNU coreutils. `bump-tested-exporter.sh` edits text byte for byte, so run the suite with those tools as well as in the `golang` image.

### Task 5: Check dashboards against an exporter tree

**Files:**
- Create: `scripts/check-dashboards-against-exporter.sh`
- Modify: the file in `internal/dashboards` that holds `TestQueriesUseMetricsTheExporterHas`, and `scripts/release_test.sh`

**Interfaces:**
- Consumes: `TestQueriesUseMetricsTheExporterHas`, which reads `../../dashboards/*.json`.
- Produces: the same test reads the directory in `DEYE_DASHBOARDS_DIRECTORY` if that variable is set. It logs the directory with `t.Logf`, and fails if the directory holds no `*.json` file.
- Produces: `scripts/check-dashboards-against-exporter.sh EXPORTER_DIRECTORY DASHBOARDS_DIRECTORY`. EXPORTER_DIRECTORY is a checkout of the exporter. Exit status 0: the dashboards use only metrics that this exporter has. Exit status 1: they use a metric that it does not have, and the test output names it. Exit status 2: the script cannot tell.

- [ ] **Step 1: Write the failing tests**

Each case uses two directories, as CI does. The exporter copy holds `go.mod`, `go.sum`, `internal/` and its own unchanged `dashboards/`. The second directory is another copy of `dashboards/`, and the script gets it as DASHBOARDS_DIRECTORY:
- `dashboards_pass`: both unchanged. Exit status 0.
- `unknown_metric`: in one file of the second directory, every `deye_` becomes `deye_unknown_`. Exit status 1 [`deye_unknown_`]. The exporter copy's own dashboards are clean, so this case also proves that the script reads the directory it was given.
- `check_is_blind`: in the exporter copy, the test source reads `DEYE_OTHER_DIRECTORY` and not `DEYE_DASHBOARDS_DIRECTORY`. Exit status 2 [`cannot see`].
- `no_dashboards_package`: the exporter copy has no `internal/dashboards`. Exit status 2 [`no dashboards check`].
- `no_dashboard_files`: the second directory is empty. Exit status 2 [`no dashboard files`].

- [ ] **Step 2: Run the tests to see them fail**

Run: the Docker command. Expected: `FAIL: dashboards_pass`.

- [ ] **Step 3: Make the test read `DEYE_DASHBOARDS_DIRECTORY`**

- [ ] **Step 4: Write the script**

It runs this command inside EXPORTER_DIRECTORY, with an absolute path in the variable:

```bash
DEYE_DASHBOARDS_DIRECTORY="$directory" go test -count=1 \
  -run '^TestQueriesUseMetricsTheExporterHas$' ./internal/dashboards
```

Order:
1. Exit 2 unless EXPORTER_DIRECTORY holds `internal/dashboards` [`no dashboards check`] and DASHBOARDS_DIRECTORY holds a `*.json` file [`no dashboard files`].
2. Prove that the check sees the files. Copy the dashboards, change every `deye_` to `deye_unknown_` in the copy, and run the command on the copy. If that run passes, exit 2 [`cannot see`]: this exporter version cannot test other dashboards.
3. Run the command on DASHBOARDS_DIRECTORY. Exit 0 if it passes. Otherwise print its output and exit 1.

- [ ] **Step 5: Run the tests, lint and commit**

Run: the Docker command. Expected: an `ok` line for every case, and exit status 0.
Run: the `go vet` and `go test -race` command from `CLAUDE.md`. Expected: pass.
Run: `shellcheck scripts/*.sh`. Expected: no output.

```bash
git add scripts internal/dashboards
git commit -m "Check dashboards against another version of the exporter"
```

### Task 6: Publish a dashboards release and move its tested version

**Files:**
- Create: `scripts/publish-dashboards-release.sh`, `scripts/bump-tested-exporter.sh`
- Modify: `scripts/release_test.sh`

**Interfaces:**
- Consumes: `check-release-tag.sh`, `latest-release.sh`, and the fake `gh` of Task 2.
- Produces: `scripts/publish-dashboards-release.sh TAG EXPORTER_TAG DIRECTORY`. Behavior, in order:
  The script works from the repository root. The assets are the files `DIRECTORY/*.json` in `LC_ALL=C` order, then the root's licence, written as `LICENSE`.
  1. Make three checks before any `gh` call, and fail if one does not hold: TAG is a dashboards tag [`release tag`], EXPORTER_TAG is an exporter tag [`release tag`] without a hyphen [`pre-release`], and DIRECTORY holds a `*.json` file [`no dashboard files`].
  2. Run `gh release view TAG --json assets --jq '.assets[].name'`. If it succeeds, upload only the missing assets and leave the notes as they are. Then apply the draft rule of `publish-release.sh` [`draft`], and stop. A failed view is read as in `publish-release.sh`: only `release not found` means "no release", and any other failure fails [`release view`].
  3. Run `scripts/latest-release.sh dashboards TAG` for the previous release. Run `git log --format='- %s' <range> -- "DIRECTORY/*.json"`. The range is `<previous>..TAG`, or TAG alone if there is no previous release. If the list is empty, fail [`no dashboard changed`].
  4. Run `gh release create TAG --verify-tag --title TAG --latest=false --notes-file -`, then `--prerelease` if TAG has a hyphen after `dashboards-`, then the assets. The notes on standard input are:

```markdown
Latest exporter version tested against: `<EXPORTER_TAG>`

CI tests these dashboards against each new exporter release and updates the line above. The test finds a metric that the dashboards query and the exporter no longer has.

## Changes

<the list>
```

- Produces: `scripts/bump-tested-exporter.sh DASHBOARDS_TAG EXPORTER_TAG`. Behavior, in order:
  1. Fail before any `gh` call unless DASHBOARDS_TAG is a dashboards tag [`release tag`] and EXPORTER_TAG is an exporter tag [`release tag`] without a hyphen [`pre-release`].
  2. Read the notes with `gh release view DASHBOARDS_TAG --json body --jq .body`.
  3. Count the lines that start with `Latest exporter version tested against:`. If the count is not 1, fail without an edit [`exactly one line`].
  4. If EXPORTER_TAG is not higher than the version in that line, in version order, print that the line is kept and stop without an edit.
  5. Put EXPORTER_TAG between the backticks of that line, and send the notes with `gh release edit DASHBOARDS_TAG --latest=false --notes-file -`. Every other byte stays, CR characters included. The one exception is newlines at the very end, which the shell drops.

- [ ] **Step 1: Write the failing tests**

The publish cases also put a fake `git` first on `PATH`. It appends its arguments to `$GIT_CALLS` and prints `$FAKE_GIT_LOG`. Each case compares `$GH_CALLS`, `$GIT_CALLS` and `$GH_NOTES` with the expected text:
- `dashboards_first`: tag `dashboards-1.0.0`, exporter `0.3.0`, `FAKE_RELEASES` holds `0.3.0`, and the log has two lines. The `git` range is `dashboards-1.0.0`. The create call has `--latest=false`, no `--prerelease`, the three dashboard files and `LICENSE`. `$GH_NOTES` is the text above with `0.3.0` and the two lines.
- `dashboards_later`: tag `dashboards-1.1.0`, and `FAKE_RELEASES` also holds `dashboards-1.0.0`. The `git` range is `dashboards-1.0.0..dashboards-1.1.0`.
- `dashboards_pre_release`: tag `dashboards-1.1.0-rc.1`. The create call has `--prerelease`.
- `dashboards_no_change`: an empty log. The script fails [`no dashboard changed`], and no create call is made.
- `dashboards_existing`: `FAKE_RELEASE_EXISTS=yes` and all four names in `FAKE_VIEW`. Calls: the two views only. With `FAKE_DRAFT=true` the script fails [`draft`].
- `dashboards_view_fails`: `FAKE_VIEW_FAILS=yes`. The script fails [`release view`]. Calls: the view only.
- `dashboards_bad_exporter`: exporter tag empty, `v0.3.0` or `dashboards-1.0.0` [`release tag`], or `0.3.0-rc.1` [`pre-release`]. The script fails and `$GH_CALLS` is empty.

The bump cases set `FAKE_RELEASE_EXISTS=yes` and put the notes in `FAKE_VIEW`. The notes have a hand-written paragraph before the line and one after it:
- `bump_forward`: the line has `0.3.0`, the exporter is `0.4.0`. One edit call. `$GH_NOTES` differs from the notes only in that version.
- `bump_version_order`: `0.9.0`, then `0.10.0`. One edit call.
- `bump_same` and `bump_older`: the line has `0.4.0`, the exporter is `0.4.0` or `0.3.9`. No edit call.
- `bump_crlf`: every line of the notes ends with CR LF. `$GH_NOTES` keeps every CR.
- `bump_no_line` and `bump_two_lines`: the script fails [`exactly one line`], with no edit call.
- `bump_pre_release`: exporter `0.4.0-rc.1`. The script fails [`pre-release`] and `$GH_CALLS` is empty.

- [ ] **Step 2: Run the tests to see them fail**

Run: the Docker command. Expected: `FAIL: dashboards_first`.

- [ ] **Step 3: Write the two scripts**

- [ ] **Step 4: Run the tests, lint and commit**

Run: the Docker command. Expected: an `ok` line for every case, and exit status 0.
Run: `shellcheck scripts/*.sh`. Expected: no output.

```bash
git add scripts
git commit -m "Publish a dashboards release and record the exporter version it was tested against"
```

### Task 7: The workflows and the documents

**Files:**
- Create: `.github/workflows/dashboards.yml`
- Modify: `.github/workflows/ci.yml`, `README.md`, `dashboards/README.md`, `CLAUDE.md`, `docs/superpowers/specs/2026-12-25-adapt-to-inverter-settings-design.md` (lines 140-141), `docs/superpowers/plans/2026-12-25-publish-dashboards.md` (Task 4 and Task 6)

**Interfaces:**
- Consumes: the scripts of Tasks 2, 5 and 6, with the arguments given there.
- Produces: the workflow `dashboards`, and the jobs `dashboards-check` and `dashboards-bump` in `ci.yml`.

- [ ] **Step 1: Add two jobs to `ci.yml`, after `release`**

```yaml
  # Does the newest dashboards release work with this exporter? A failure here does
  # not stop the exporter release: it stops the job below and turns the run red.
  dashboards-check:
    if: github.ref_type == 'tag' && !contains(github.ref_name, '-')
    needs: test
    runs-on: ubuntu-latest
    outputs:
      tag: ${{ steps.check.outputs.tag }}
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0

      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod

      - name: Test the released dashboards against this exporter
        id: check
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          tag=$(scripts/latest-release.sh dashboards)
          if [ -z "$tag" ]; then
            echo "no dashboards release yet"
            exit 0
          fi
          git worktree add --detach "$RUNNER_TEMP/released" "$tag"
          scripts/check-dashboards-against-exporter.sh . "$RUNNER_TEMP/released/dashboards"
          echo "tag=$tag" >> "$GITHUB_OUTPUT"

  # Writes one line in the notes of that dashboards release. It runs no Go.
  dashboards-bump:
    if: needs.dashboards-check.outputs.tag != ''
    needs: [release, dashboards-check]
    runs-on: ubuntu-latest
    permissions:
      contents: write
    concurrency:
      group: dashboards-release-notes
    steps:
      - uses: actions/checkout@v7

      - name: Record this exporter in the dashboards release
        env:
          GH_TOKEN: ${{ github.token }}
          DASHBOARDS_TAG: ${{ needs.dashboards-check.outputs.tag }}
        run: scripts/bump-tested-exporter.sh "$DASHBOARDS_TAG" "$GITHUB_REF_NAME"
```

- [ ] **Step 2: Write `.github/workflows/dashboards.yml`**

```yaml
name: dashboards

on:
  push:
    tags: ["dashboards-*"]

permissions:
  contents: read

jobs:
  test:
    runs-on: ubuntu-latest
    outputs:
      exporter: ${{ steps.exporter.outputs.tag }}
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0

      - name: Check the release tag
        run: |
          scripts/check-release-tag.sh dashboards "$GITHUB_REF_NAME"
          if ! git merge-base --is-ancestor HEAD origin/main; then
            echo "tag $GITHUB_REF_NAME is not on main" >&2
            exit 1
          fi

      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod

      - name: Vet
        run: go vet ./...

      - name: Test
        run: go test -race ./...

      # The tests above use the exporter of this commit. This step uses the
      # newest released exporter, which is the version the notes will name.
      - name: Test the dashboards against the newest exporter release
        id: exporter
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          tag=$(scripts/latest-release.sh exporter)
          if [ -z "$tag" ]; then
            echo "no exporter release yet: release the exporter first" >&2
            exit 1
          fi
          git worktree add --detach "$RUNNER_TEMP/exporter" "$tag"
          scripts/check-dashboards-against-exporter.sh "$RUNNER_TEMP/exporter" dashboards
          echo "tag=$tag" >> "$GITHUB_OUTPUT"

  release:
    needs: test
    runs-on: ubuntu-latest
    permissions:
      contents: write
    concurrency:
      group: dashboards-release-notes
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0

      - name: Publish the dashboards release
        env:
          GH_TOKEN: ${{ github.token }}
          EXPORTER_TAG: ${{ needs.test.outputs.exporter }}
        run: scripts/publish-dashboards-release.sh "$GITHUB_REF_NAME" "$EXPORTER_TAG" dashboards
```

Run: `actionlint`. Expected: no output.
Run: `git diff main -- .github/workflows/ci.yml`. Expected: only the two added jobs.

- [ ] **Step 3: Update the documents**

- `README.md`, section `## Releases`: the dashboards have their own tags, `dashboards-X.Y.Z`. A dashboards release holds the three files and `LICENSE`. Its notes name the latest exporter version that it was tested against, and CI moves that version.
- `dashboards/README.md`: the same, and what the test covers. It finds a metric that the dashboards query and the exporter does not have. It does not open Grafana, and it says nothing about exporter versions older than the one named at the release.
- `CLAUDE.md`: two tag series and two workflows. `ci.yml` has six jobs, not four, and `dashboards.yml` has two. The tested version lives only in the release notes, and only `scripts/bump-tested-exporter.sh` edits it. The check first proves that it can fail. To cut a dashboards release, an exporter release with the directory check must exist.
- The design, lines 140-141: exporter and dashboards have separate versions, and the deployment names both.
- The dashboards plan: Task 4 no longer creates `LICENSE`. Task 6 tags the exporter, then the dashboards, and the deployment pins the image tag and the dashboards tag.

- [ ] **Step 4: Run everything and commit**

Run: the Docker command, then the `go vet` and `go test -race` command. Expected: both pass.

```bash
git add .github README.md dashboards/README.md CLAUDE.md docs
git commit -m "Release the dashboards under their own tags and keep their tested exporter version current"
```

### Task 8: The first dashboards release (each step needs the owner's command)

- [ ] **Step 1: Push the branch, open a pull request, and merge it**

Expected on the pull request's run: `test`, `image` and `binaries` succeed. The other jobs are skipped.

- [ ] **Step 2: Publish an exporter release from the merged `main`**

The newest exporter release must contain the check of Task 5. An older one cannot test other dashboards.
Expected: `dashboards-check` prints "no dashboards release yet", and `dashboards-bump` is skipped.

- [ ] **Step 3: Rehearse with a pre-release**

Warning: this step publishes a public pre-release on GitHub. It pushes nothing to Docker Hub. Removing the pre-release later is a separate decision.

Run: `git fetch origin && git tag dashboards-1.0.0-rc.1 origin/main && git push origin dashboards-1.0.0-rc.1`
Expected:
- The workflow `dashboards` runs, and no `ci` run starts for this tag. Docker Hub gets no new tag.
- The release is a pre-release with four assets: three dashboard files and `LICENSE`.
- Its notes start with the line that names the exporter release of Step 2, and list the commits that changed the dashboards.
- `gh release list` still marks the exporter release "Latest".

- [ ] **Step 4: Publish the first dashboards release**

The owner chooses the number. `dashboards-1.0.0` is the proposal. Push the tag.
Expected: as in Step 3, but a full release.

- [ ] **Step 5: Watch the next stable exporter release**

A pre-release does not move the line, so this step waits for the next real exporter release.
Expected: `dashboards-bump` changes the version in the line, and the rest of the notes stays as it was.
