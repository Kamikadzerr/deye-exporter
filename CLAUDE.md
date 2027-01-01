# CLAUDE.md

Prometheus exporter for Deye hybrid inverters (single-phase and three-phase) reached over a Solarman V5 logger (TCP 8899) or a Modbus TCP gateway (TCP 502). Module `deye-exporter`, Go 1.26. The VictoriaMetrics + Grafana stack and dashboards that consume it live in a separate deployment repository.

Read `README.md` for user-facing behavior, the full flag/env table, and published image tags. This file covers what isn't obvious from reading the code.

## Build and test

Without a local Go toolchain, run it through Docker:

```sh
docker run --rm -v "$PWD":/src -w /src -v deye-gomod:/go/pkg/mod golang:1.26.5-bookworm \
  sh -c 'go vet ./... && go test -race ./...'
```

The named `deye-gomod` volume keeps the module cache between runs. Use `golang:1.26.5-alpine` only for non-race builds — `-race` needs glibc.

Container build: `docker build -t deye-exporter:local .` (BuildKit, cross-compiles static binary into `scratch`).

## CI and published images

`.github/workflows/ci.yml` has four jobs. `test` runs `go vet` and `go test -race` on every pull request and push. `image` needs `test` and `binaries`, builds linux/amd64 + linux/arm64, and pushes to Docker Hub `kamikadzerr/deye-exporter` only on a push to `main` (`sha-<short>`) or a version tag `X.Y.Z` (the tag name, `sha-<short>`, and `latest` if the tag has no hyphen). Pull requests build but never push. `binaries` needs `test`, builds the release archives and verifies them on every pull request and push, and uploads them as the workflow artifact `binaries`. `release` runs only on a tag, needs `image` and `binaries`, and publishes that artifact as the GitHub release. Docker Hub credentials are the repo's Actions secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`; nothing else uses them.

Rules for releases:

- `release` can write to the repository (`contents: write`), so it builds nothing: it publishes what `binaries` built and verified.
- The scripts never replace or delete a release or an asset. A rerun for an existing release uploads only the missing files, and it fails if the release is a draft, because the owner publishes a draft by hand.
- A version tag has no letter before it: `0.2.0`, not `v0.2.0`. The image tag and `deye_exporter_build_info` carry the same text.
- A tag that starts CI (a digit or `v` first) must be a version on `main`. Otherwise `test` fails, before the image push. The tag filter includes `v*` so that a `v` tag starts a run and fails there. This holds only for a commit that has this workflow: a commit older than the merge runs the old one, where a `v` tag pushes the image and moves `latest`, and a tag without a letter starts no run.
- The binaries follow `ARG GO_VERSION` in the Dockerfile. Change it there, and both the image and the binaries move.
- The stamp is checked by searching the binary, because the linker ignores a misspelled `-X` symbol. `verify-release.sh` searches for the version and the commit, and `scripts/release_test.sh` for the build date.
- `binaries` runs `scripts/release_test.sh` on the runner. `ubuntu-latest` is Ubuntu 26.04 today, and the base image of that release has uutils coreutils, not GNU coreutils. The Docker image for local runs is Debian with GNU coreutils. A script can pass in one and fail in the other, so the run on a pull request is the real check.
- `binaries` lints the scripts on a branch and a pull request, not on a tag. A newer shellcheck on the runner must not block a tag whose commit was linted on its way to `main`.
- A new target is one line in `scripts/release-targets.txt` and one name in the README. Without the name, `scripts/release_test.sh` fails, and `binaries` runs it.
- `latest` follows the stable tag that was pushed last. The raw `latest` line is on only for a tag without a hyphen. `flavor: latest=false` stays, because the action otherwise adds `latest` for every pushed tag, pre-releases included. A tag for an older version, or a rerun of the `image` job of an older stable tag, moves `latest` back. Two stable tags pushed close together race for it, because each tag has its own run. `scripts/release_test.sh` fails if one of these lines changes.
- `image` needs `binaries`, so no image is pushed unless the archives build and pass their checks.

A stable tag moves `latest` on a public image that the deployment pulls, so treat a stable tag as a release. A merge to `main` pushes only `sha-<short>`. The `VERSION` build arg is the tag name or `sha-<short>`, and surfaces in `deye_exporter_build_info`.

The Dockerfile cross-compiles on `$BUILDPLATFORM` and its final stage is `scratch` + `COPY`, so the multi-arch build needs no QEMU. Keep it that way: a `RUN` in the final stage would need emulation on the arm64 leg.

## Architecture

Four packages, one direction of dependency: `cmd/deye-exporter` → `internal/{config,deye,exporter}`; `exporter` imports `deye`; `deye` and `config` import nothing local.

- `internal/deye/profile.go` — `Profile` binds a catalog to its register blocks and the device-type values it decodes, plus `Identity`/`ResolveProfile` for auto-detection.
- `internal/deye/catalog.go` — types, helpers, and the 86-metric `SinglePhase` profile.
- `internal/deye/catalog_single_phase_12_16k.go` — `SinglePhase12To16K`: the single-phase catalog with the scales that differ on 12 kW and larger units, derived by `rescaledMetrics` and `withoutMetrics`.
- `internal/deye/catalog_three_phase.go` — the 72-metric `ThreePhaseHV` profile.
- `internal/deye/firmware.go` — per-family firmware registers and `SnapshotClient.Identity`, which rereads the identity block for `deye_inverter_firmware_info`.
- `internal/deye/client.go` — `RegisterReader` (the transport seam) and `SnapshotClient`, which reads the profile's blocks in ≤100-register chunks through it. `NewReader` is the Solarman V5 transport over `github.com/snowirbis/solarman`.
- `internal/deye/modbus_tcp.go` — `ModbusTCPReader`, the stdlib-only Modbus TCP transport, plus the `Transport*` names and `DefaultPort`. `main` picks the reader from `-transport`; nothing above the reader knows which one is in use.
- `internal/deye/rules.go` — `Condition` and `Omission`: what the inverter says does not apply to it. Add a rule here instead of a special case in the decoder.
- `internal/deye/settings.go` — the settings published by name, and the settings area that is watched for any change.
- `internal/deye/pv_strings.go` — `DEYE_PV_STRINGS`, the user's word on which solar inputs exist.
- `internal/deye/decoder.go` — pure register-map → `map[string]float64`.
- `internal/deye/discovery.go` — scrapes `cover_mid` out of `http://<host>/status.html` when no logger serial is configured.
- `internal/exporter/` — buffering, aggregation, Prometheus registration, HTTP handlers.

### Phase and PV string are labels, not name suffixes

`deye_grid_voltage{phase="l1"}`, `deye_pv_power{string="1"}` — one metric name, several
series. That is what lets a single dashboard panel render one phase on a single-phase unit,
two on a split-phase one and three on a three-phase one without profile-specific queries.
Consequences:

- `Metric.SeriesKey()` (not `Metric.Name`) keys every map in `internal/exporter` and the
  result of `DecodeAll`. Name alone is no longer unique.
- Every metric sharing a `Name` must declare identical label keys, or Prometheus panics at
  registration. `TestMetricsSharingANameShareLabelKeys` catches it first.
- `phase` is `l1`/`l2`/`l3`, or `combined` where one register covers the whole output
  (single-phase `deye_load_voltage`). Do not invent new phase spellings — the dashboards
  legend on `{{phase}}` and a fourth value would silently look like a new phase.
- A single-phase profile catalogs `l2`, but `DecodeAll` leaves it out when the unit's Grid Type
  (`0x011E`) has one live wire (`singlePhaseOmissions`). Decide this on the setting, never on L2
  reading 0 alone: a split-phase unit also reads 0 on a leg during an outage. Voltage on L2
  overrules the setting, because 0 is also what a unit reads that does not implement `0x011E`.

### A wrong profile is silent, so it is checked

Register windows overlap between Deye models: point the single-phase profile at a
three-phase unit and every read succeeds, because it lands in that unit's *settings*
region. Nothing in the poll path can notice — `deye_up` stays 1, `/-/ready` stays 200, and
the exporter publishes a 10 Hz grid and a −100 °C battery with total confidence. The
all-or-nothing snapshot rule only catches *missing* registers, never wrong-meaning ones.

`main` reads the identity block once at startup (`ReadIdentityRegisters`) and calls
`ResolveProfile`, which either selects a profile from register `0x0000` and, where
profiles share it, the rating (`-profile auto`, the default) or verifies the one you named
against both. Either way a mismatch is fatal. Do not make this check optional, non-fatal,
or lazy — it is the only thing separating a misconfiguration from a plausible fiction.

Only `0x0000` means the same thing on every model. The rest of the identity block
(`0x000B`-`0x0017`: rated power, phases, MPPTs, firmware) carries the three-phase family's
layout; the single-phase units answer those registers with values that fit no layout at all
(`0x0016` reads `0x1A08` there, decoding as 8 phases and 10 MPPTs). Hence
`Profile.ExtendedIdentity` gates phases, MPPTs and firmware, and `Profile.Identity`
range-checks whatever survives. A register that answers but means something else is more
dangerous than one that does not answer, because it looks like data.

The rating is the exception: each profile names its own location in
`Profile.RatedPowerRegisters` (low word, high word, 0.1 W). Three-phase keeps it at
`0x0014`/`0x0015`; single-phase keeps it at `0x0010`/`0x0011`, verified on an 8 kW and a
16 kW unit.

The two single-phase profiles share device type `0x0003` and differ in scale: 12 kW
and larger units report grid, CT and load power (`0x00A7`-`0x00AB`, `0x00B0`-`0x00B2`) in
10 W and battery current (`0x00BF`) in 0.1 A. Through the smaller map those read ten times
too small and still pass every plausibility check except V×I≈P, which is how it was found.
`MinRatedPowerW`/`MaxRatedPowerW` split them at 12 kW, and an unreadable rating falls back
to `single-phase` with a warning. The split only sets the default scale: `0x0036` overrides
it (see "Scales can follow the firmware"). `TestProfilesSharingADeviceTypeAreSeparatedByRating`
enforces the split for any future pair. The larger profile's PV scales are unverified (the
verified unit has no panels); confirm them with V×I≈P before trusting them.

The larger profile also leaves out `deye_dc_temperature`, listed in
`singlePhase12To16KOmitted`. Its register `0x005A` reads a constant raw 495 (−50.5 °C) on
the verified 16 kW unit, and Deye Cloud shows the same value. The catalog file records the
firmware that was checked (control board `0x9028`, comm board `0xC382`) and a TODO to
recheck `0x005A` on newer firmware. Scales are firmware-dependent: one SUN-16K's battery
current changed tenfold in a control-board update. Rerun the V×I≈P checks after a firmware
change before trusting the values.

Scales differ between the low- and high-voltage three-phase variants (battery voltage
×0.01 vs ×0.1, battery and per-string PV power ×1 vs ×10). Both are self-consistent under
V×I≈P, so arithmetic cannot tell them apart; only `0x0000` can. `ThreePhaseHV` deliberately
deviates from the upstream community definition in two places, both verified against real
hardware: the three temperatures need the `1000` offset (upstream omits it, putting a warm
heatsink at 146 °C). The signed three-phase battery current and power registers already
use the same "negative means charging" convention as the single-phase profile and must
not be negated; live PV/load balance and SOC direction verify that sign.

### Read-only is an invariant

No Modbus write path exists anywhere, deliberately. Do not add register writes, a control API, or a "set" endpoint without an explicit request — the exporter's safety story and the licensing note in the README (protocol behavior was studied, not copied, from GPL sources) both depend on it.

Both transports build only function `0x03` (read holding registers). `ModbusTCPReader` constructs its frames by hand, so this is enforced by test: the fake server in `modbus_tcp_test.go` records any other function code as a violation, which fails every test in that file.

### Modbus TCP replies carry no address

A Modbus TCP response does not repeat the start register it answers, so a late reply to a timed-out request is well-formed data for the next request's registers. `ModbusTCPReader` therefore matches transaction, protocol, unit, function and byte count on every reply, and closes the connection after **any** error. Do not keep the connection open across an error "for efficiency": a mutation test showed the next read then parses the previous reply's body as a header. A short reply without the byte-count check panics the process.

### Poll and publish are decoupled

`RunPoller` polls on a ticker and only appends into an in-memory ring buffer. Gauge values are computed and set in `Publish()`, which runs **on each `/metrics` scrape** (`internal/exporter/http.go:19`). Changing a gauge's value from anywhere else breaks that contract.

Firmware versions follow the same split: `refreshFirmware` rereads the identity block every five minutes, between a successful snapshot and its decoding, on the poll loop's own goroutine, because `ModbusTCPReader` has no lock and is not safe for concurrent use. It must stay outside the snapshot: a failed firmware read may not fail a poll, change `deye_up`, or drop the last known version. A block whose device type does not fit the profile is rejected, since an inverter restarting after an update can answer with garbage.

The settings area (`refreshSettings`, `internal/exporter/watch.go`) works the same way: a round every five minutes, on the poll goroutine, after the poll is recorded. It reads one block per poll and tries a failed one again on the next: reading the whole area at once failed on every try against slow loggers. After three failures the round goes on without the block, because models differ in how far their settings reach. It must stay outside the snapshot, and it waits one poll when the firmware was read in this one. Named settings (`recordSettings`) come from the snapshot itself. Both count a change only when two readings agree with no failed poll between them, because an inverter that restarts can answer with the same garbage before and after an outage. Setting names, their values and the register label are stored history: add to them, never rename them.

### Scales can follow the firmware

`Profile.FirmwareScales` lists scales that only some firmware versions use. The catalog holds the default, and `Profile.ForFirmware` applies the rest. There are two rules: from control board `0x1098`, `ThreePhaseHV` energy counters are whole kWh, not 0.1 kWh; and on `SinglePhase12To16K`, control board `0x9000`-`0x9026` reports battery current in 0.01 A, not 0.1 A. The evidence is next to each rule; a new one needs the same, including a unit seen on each side of the version. On single-phase units the first digit of the version is the model, so bound a rule there with `BeforeVersion`.

Prefer a register that states the scale over a version. Single-phase units give the step of their AC power registers in `0x0036` (1 or 10 W), and `UnitScales` applies it per snapshot, over the rating-based default. A firmware rule wins over it for the registers it names.

- A failed poll marks the firmware unconfirmed, and it is reread before the next reading is decoded. Do not move that check after `recordSuccess`: one counter value at the wrong scale looks like a reset and adds the lifetime total to every `increase()` across it.
- While it is unconfirmed, only `FirmwareScaledSeries` are withheld. The rest of the snapshot is published.
- `ForFirmware` always starts from the configured catalog, because Deye also downgrades units.

### All-or-nothing snapshots

`readAll` discards the entire snapshot if any block errors *or* returns fewer registers than requested; `DecodeAll` fails the whole snapshot if any single metric's register is missing. There is no partial publish. A newly added metric whose register the device doesn't answer will silently kill every metric.

The exception is `Profile.OptionalRegisters`: settings that carry no metric. Each range is tracked on its own (`optionalRange`), so a unit without a newer setting keeps the power step in `0x0036`. A range that was never answered is dropped after three failed polls that it caused: its request must work without the range and then fail again with it. A dropped range is tried again every five minutes. Once answered, a range is never dropped, because it can select a scale. Keep each range inside one request, and no two in the same one. Put a new settings register there unless every supported unit is known to have it.

### The three timing knobs are coupled

`capacity = ceil(ValidationDelay / PollInterval)` — a gauge publishes nothing until its buffer is full, so metrics take roughly `ValidationDelay` to appear after start. Two independent expiries then apply: buffer state is dropped at `2 * ValidationDelay`, `lastUpdate` state at `MetricExpiration`. `Config.Validate` enforces `ValidationDelay >= PollInterval` and `MetricExpiration > 2 * ValidationDelay`; keep those invariants if you touch the timing code.

`Aggregation` decides which value is published: `Average` over the buffer for instantaneous electrical readings, `Latest` for energy counters, alerts, and time-of-use settings.

## Conventions

- **Adding or changing a metric** means three coordinated edits in the profile you are touching: the entry in its catalog file, an address inside one of that profile's `RegisterBlocks` (`catalog_test.go` fails otherwise), and its pinned count in `catalog_test.go` (86 single-phase, 85 single-phase-12-16k, 72 three-phase). `SinglePhase12To16K` is derived from the single-phase catalog, so a single-phase metric lands in both unless it is listed in `singlePhase12To16KOmitted` (with the evidence that the larger units do not report it); a register whose scale differs on the larger units goes in `singlePhase12To16KScales` and its test, with the V×I≈P evidence. Adding a labelled series also means matching label keys across every metric of that name.
- Register addresses are always hex-literal and 4-wide: `0x00BA`.
- Identifiers are spelled out, not abbreviated — `response`, `registers`, `definition`, `discoveryCancel`. Single letters appear only as method receivers. Match this; it is consistent across the whole codebase.
- Tests are stdlib-only table/fake style. No testify, no mocking framework. Inject a clock via `newWithClock` and a transport via `NewSnapshotClientWithReader`.
- Errors wrap with `%w` and a lowercase verb-phrase prefix (`"read complete inverter snapshot after %d attempt(s): %w"`).
- Every config flag has a matching `DEYE_*` env var wired as the flag's *default*, so flags win over env. New options must follow that pattern and be validated in `Config.Validate`.

## Gotchas

- Never commit real device addresses, logger serials, site names, or credentials. This repository is public. Tests use the TEST-NET range (`192.0.2.0/24`) and obviously fake values.
- Metric names, label keys, and label values (`phase`, `string`) are a contract with the dashboards in the deployment repository. Renaming one does not fail anything here; the matching panels just go empty there. Change them only together with the dashboards.
- `.dockerignore` excludes `*.md`, so docs are not in the build context.
- `/-/healthy` only reports the process is alive. `/-/ready` is gated on data *staleness*, not on the last poll's outcome — one failed poll over fresh data keeps it 200. `deye_up` is the instantaneous signal; do not re-couple the two.
- `deye_total_energy_bought` is 32-bit across `0x004E` and `0x0050`, skipping `0x004F` (grid frequency) between its halves. Non-contiguous register pairs are legal here; `catalog_test.go` pins this one.
- `deye_total_grid_production` (single-phase `0x003F`/`0x0040`, signed 32-bit) is not grid export, despite the name it inherited from the community map. It is the inverter's net AC energy: it rises while the inverter delivers and falls while it draws from the AC side, so a unit without PV that charges from the grid reads negative. Without PV, its change matches load − bought + sold, on grid and during outages alike (within 1% over 91 outages on an 8 kW and a 16 kW unit). A generator on the GEN port breaks that match without the counter being wrong: it feeds the load past the inverter and charges the battery through it, so subtract its energy too. Grid export is `deye_total_energy_sold`. `catalog_test.go` pins the signed decode; do not "fix" the sign.
