# Adapt the Exporter to Inverter Settings: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The exporter publishes only what applies to the inverter it reads, and records every change of the inverter's settings.

**Architecture:** Profiles gain declarative rules (`Omission`, `Condition`) and named settings (`Setting`). `DecodeAll` applies the rules to the registers of the same snapshot. The exporter publishes named settings from the snapshot, and reads the whole settings area every five minutes on the poll goroutine, the way `refreshFirmware` works today.

**Tech Stack:** Go 1.26, `prometheus/client_golang`, stdlib tests.

**Spec:** `docs/superpowers/specs/2026-12-25-adapt-to-inverter-settings-design.md` (parts 1 and 2). Part 3 has its own plan: `2026-12-25-publish-dashboards.md`.

## Global Constraints

- Only Modbus function `0x03`. No write path, no control endpoint.
- A metric is left out only when the inverter or the user says it does not apply, never because it reads zero.
- If a setting cannot be read, or has a value we do not know, the metric stays.
- A failed settings read never fails a poll and never changes `deye_up`.
- No existing metric or label is renamed.
- This repository is public: no real addresses, serials or site names, also not in tests, docs or commit messages. Tests use `192.0.2.0/24`.
- Register addresses are hex and 4 wide (`0x00BA`). Identifiers are spelled out. Single letters only as receivers.
- Tests are stdlib only, with fakes. Errors wrap with `%w` and a lowercase verb phrase.
- Every flag has a `DEYE_*` variable as its default and is validated in `Config.Validate`.
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.
- Do not push, open a pull request, merge or deploy without the owner's word.

Test command for every task: `go vet ./... && go test -race ./...`

**Delivery:** tasks 1-5 are step 1 of the spec and task 6 is step 2, each its own pull request. Task 7 runs before each of them. The branch builds on `fix/hide-unused-l2`, which goes out with step 1.

## Review Focus

1. A unit that answers the added registers but has a short outage must not lose its settings, because the power step decides a scale (Task 1).
2. `DEYE_PV_STRINGS` typed by hand as `" 1, 2 "`, `None`, `0`, `1,1` or `5` on a unit with fewer inputs (Task 4).
3. An inverter that restarts answers once with zeros: no settings change may be recorded (Tasks 5 and 6).
4. A register that changes at every read must not make the exporter read the settings area on every poll (Task 6).
5. Firmware and settings reads falling due in the same poll must not add up to a gap in the metrics (Task 6).

## Files

| File | Responsibility |
| --- | --- |
| `internal/deye/rules.go` (new) | `Condition`, `Omission`, and the rules of each family |
| `internal/deye/settings.go` (new) | `Setting`, the named settings of each family, the watched ranges |
| `internal/deye/pv_strings.go` (new) | The solar option |
| `internal/deye/client.go` | Optional registers, reading the settings area |
| `internal/deye/decoder.go`, `profile.go`, the catalogs | Apply rules, new fields, new metrics |
| `internal/exporter/settings.go` (new) | Publish named settings and watched registers |
| `internal/config/config.go`, `cmd/deye-exporter/main.go` | `-pv-strings` and wiring |

---

### Task 1: Optional registers

A snapshot fails as a whole, so registers that only carry settings must not be able to stop an inverter that does not answer them.

**Files:** Modify `internal/deye/profile.go`, `catalog.go`, `catalog_single_phase_12_16k.go`, `client.go`, `cmd/deye-exporter/main.go`. Test `internal/deye/client_test.go`.

**Interfaces:**
- Produces: `Profile.OptionalRegisters [][2]int` (inclusive ranges, each inside a register block); `func (c *SnapshotClient) WithLogger(logger *slog.Logger) *SnapshotClient`; unexported `blocksWithout(blocks, optional [][2]int) [][2]int`.

Behaviour, settled here because the spec leaves room:
- The client starts with all registers. When every attempt fails, it reads once without the optional ones. If that works, the poll still returns the error and counts one strike.
- After three strikes in a row it goes on without the optional registers and logs one warning.
- While it runs without them, it tries all registers again every five minutes and returns to them on success.
- Once all registers have been answered in this process, it never goes on without them. A later failure is a real failure.

- [ ] **Step 1: Write the failing tests.** Add a fake `partialReader{missing [2]int, down bool, calls int}` that returns an error for a request touching `missing`, or for any request while `down`. The client takes its clock from an unexported field `now func() time.Time`.

```go
func TestSnapshotGoesOnWithoutOptionalRegisters(t *testing.T)
// missing 0x0118-0x011E: polls 1-3 return an error; poll 4 succeeds, holds 0x0117, lacks 0x011E.
// The log holds exactly one warning after ten more polls.

func TestSnapshotTriesOptionalRegistersAgain(t *testing.T)
// as above, then missing is cleared: 0x011E is still absent before 5 min and present after it.

func TestAnsweredOptionalRegistersAreNeverDropped(t *testing.T)
// one good poll, then missing 0x0036-0x003E for 20 polls: all 20 return an error.

func TestAnOutageIsNotAMissingRegister(t *testing.T)
// down for 20 polls from the start, then up: the first good snapshot holds 0x0036 and 0x011E.

func TestOptionalRegistersHoldNoMetric(t *testing.T)
// for every profile: no metric reads a register in OptionalRegisters, and every optional range lies
// inside one register block.
```

- [ ] **Step 2: Run them.** Expected: they fail to compile on `OptionalRegisters` and `WithLogger`.
- [ ] **Step 3: Implement.** Single-phase profiles: `OptionalRegisters: {{0x0036, 0x003E}, {0x0118, 0x011E}}`. `blocksWithout` cuts the ranges off the blocks. In `main`, call `WithLogger(logger)` on the client.
- [ ] **Step 4: Run all tests.** Expected: pass, and `TestSnapshotReadsExpectedChunks` still counts 4 reads.
- [ ] **Step 5: Commit:** `Keep polling inverters that do not answer the settings registers`

### Task 2: Rules in one place

**Files:** Create `internal/deye/rules.go`, `rules_test.go`. Modify `decoder.go`, `profile.go`, both single-phase catalogs, `grid_type_test.go`.

**Interfaces:**
- Produces:

```go
// Condition holds when the masked register has one of the values. A zero Mask means all bits.
// A register that is not in the snapshot never satisfies a condition.
type Condition struct {
	Register uint16
	Mask     uint16
	Values   []uint16
}
func (c Condition) holds(registers map[int]uint16) bool

// Omission leaves out the metrics it covers while all conditions hold.
type Omission struct {
	Reason string
	When   []Condition
	Covers func(Metric) bool
}

func coversNames(names ...string) func(Metric) bool
func coversPrefixes(prefixes ...string) func(Metric) bool
func coversLabel(key, value string) func(Metric) bool

Profile.Omissions []Omission
Metric.OnlyWhen   *Condition // published only while it holds
```

- [ ] **Step 1: Write the failing tests.** `TestConditionNeedsTheRegister` (missing register: false, also for value 0), `TestConditionMasks` (`0x2601` with mask 1 and value 1 holds), `TestOmissionNeedsEveryCondition`. The tests in `grid_type_test.go` stay as they are and must keep passing.
- [ ] **Step 2: Run them.** Expected: they do not compile.
- [ ] **Step 3: Implement.** `DecodeAll` skips a metric that an active omission covers or whose `OnlyWhen` does not hold. Replace `GridTypesWithoutL2` and `hasNoL2` with an omission: condition `0x011E` in `{0, 3}`, `coversLabel("phase", "l2")`.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Commit:** `Express what does not apply to an inverter as profile rules`

### Task 3: Grid connection, generator port, battery and external meter

**Files:** Modify `rules.go`, all three catalog files, `catalog_test.go`, `client_test.go`, `README.md`, `CLAUDE.md`. Test `rules_test.go`.

**Interfaces:**
- Consumes: Task 2 types, `OptionalRegisters`.
- Produces: metrics `deye_grid_connected` (`Latest`, 0 or 1) and `deye_smart_load_power` (`Average`, W); `func bitLatest(name, help string, register uint16, bit uint) Metric`.

| | Single-phase | Three-phase HV |
| --- | --- | --- |
| Blocks | `0x0138`-`0x0146` | `0x0062`-`0x0092` |
| Added to `OptionalRegisters` | `0x0144`-`0x0146` | `0x0079`-`0x0092` |
| Grid connected | `0x00C2` bit 0 | `0x0228` bit 2 |
| Generator port | `0x00EB` | `0x0085` |
| Battery control | `0x00D5` | `0x006F` |
| External meter | `0x0146` mask 1 = 1, and `0x0065` mask 8 = 8 | none |

- [ ] **Step 1: Write the failing tests**, each over every profile that has the rule:

```go
func TestGridConnectedReadsTheRelay(t *testing.T)
// single-phase: 0 -> 0, 1 -> 1. Three-phase: 7 -> 1, 3 -> 0, 4 -> 1.

func TestGeneratorPortNamesItsPower(t *testing.T)
// port 0, 2 and 9, and register missing: deye_micro_inverter_power present, deye_smart_load_power absent.
// port 1: the reverse, with the same value.

func TestBatteryMetricsFollowTheControlMode(t *testing.T)
// 1, 9: everything present. 0: exactly deye_battery_{shutdown,restart,low}_soc absent.
// 2: every metric with prefix deye_battery_, deye_bms_, deye_daily_battery_, deye_total_battery_ absent,
// every other metric present.

func TestExternalSensorIsLeftOutWithoutItsMeter(t *testing.T)
// 0x0146/0x0065: 0x2601/8 -> absent; 0x2600/8, 0x2601/0 and 0x2601/4 -> present.
```

- [ ] **Step 2: Run them.** Expected: fail on the missing metrics.
- [ ] **Step 3: Implement** the catalog entries, blocks and rules. Update the pinned counts: 86 single-phase, 85 single-phase-12-16k, 72 three-phase, in `catalog_test.go` and `CLAUDE.md`.
- [ ] **Step 4: Run all tests.** Expected: pass; the snapshot still takes 4 reads on single-phase and 5 on three-phase (add the three-phase count to `client_test.go`).
- [ ] **Step 5: Document.** README: the two new metrics, and a table of what is left out when. CLAUDE.md: rules live in `rules.go`; add one there instead of a special case in the decoder.
- [ ] **Step 6: Commit:** `Follow the generator port, battery mode, external meter and grid relay`

### Task 4: The solar option

**Files:** Create `internal/deye/pv_strings.go`, `pv_strings_test.go`. Modify `config.go`, `config_test.go`, `main.go`, `exporter.go`, `README.md`. Test also `exporter_test.go`.

**Interfaces:**
- Produces:

```go
// ParsePVStrings accepts "auto", "none" or a list such as "1,2".
type PVStrings struct { None bool; Only []int } // zero value is auto
func ParsePVStrings(text string) (PVStrings, error)
func (p Profile) WithPVStrings(selection PVStrings, inputs int) (Profile, error) // inputs 0 = unknown
Profile.SparePVStrings []string // labels of inputs above the reported number
Config.PVStrings string         // -pv-strings, DEYE_PV_STRINGS, default "auto"
```

- [ ] **Step 1: Write the failing tests.**

```go
func TestParsePVStrings(t *testing.T)
// "auto", "AUTO", " none ", "None", "1,2", " 1, 2 " parse. "", "0", "-1", "1,1", "1,,2", "one" are errors.

func TestWithPVStrings(t *testing.T)
// three-phase, auto, 3 inputs: SparePVStrings == ["4"], Metrics unchanged. auto, 0: none spare.
// none: no deye_pv_* metric, no deye_daily_production, no deye_total_production, all others kept.
// "1,2": strings 3 and 4 gone, production kept. "5": an error that names the inputs 1-4.

func TestSpareInputAppearsOnceItProducesPower(t *testing.T) // exporter
// spare string "4": no series while power is 0. One poll with 50 W: all three series of string 4
// are published from then on, also after power returns to 0, and exactly one warning is logged.
```

- [ ] **Step 2: Run them.** Expected: they do not compile.
- [ ] **Step 3: Implement.** `Config.Validate` calls `ParsePVStrings`. `main` applies `WithPVStrings(selection, identity.MPPTs)` right after `Identity`; an error is fatal. `Exporter.decode` drops the spare strings until one shows power.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Document** the flag in the README table, and commit: `Let the user say which solar inputs exist`

### Task 5: Named settings

**Files:** Create `internal/deye/settings.go`, `settings_test.go`, `internal/exporter/settings.go`, `settings_test.go`. Modify `exporter.go`, `profile.go`, `README.md`.

**Interfaces:**
- Produces:

```go
type Setting struct {
	Name     string
	Register uint16
	Mask     uint16 // zero means all bits
	Values   map[uint16]string
}
Profile.Settings []Setting
func (p Profile) SettingValues(registers map[int]uint16) map[string]string // missing register: no entry
func (e *Exporter) recordSettings(registers map[int]uint16, logger *slog.Logger)
```

- Metric: `deye_inverter_setting_info{setting, value} 1`.
- The names, registers, masks and values are the table in part 2 of the spec, copied exactly.

- [ ] **Step 1: Write the failing tests.**

```go
func TestSettingValues(t *testing.T)
// one row per line of the spec's table, for each family; plus work_mode 7 -> "7", and a missing
// register -> no entry.

func TestEverySettingIsInTheSnapshot(t *testing.T) // register inside a block of its profile

func TestSettingIsPublishedAfterTwoEqualSnapshots(t *testing.T)
// generator_port 0,0 -> "generator". Then 1 -> still "generator". Then 1 -> "smart_load" only,
// and one log line with setting, previous and current.

func TestOneOddSnapshotIsNotASettingsChange(t *testing.T)
// 1,1, then a snapshot with every setting 0, then 1: the series never change, nothing is logged.
```

- [ ] **Step 2: Run them.** Expected: they do not compile.
- [ ] **Step 3: Implement.** `Poll` calls `recordSettings` after `recordSuccess`. `Publish` brings the series in line the way `publishFirmware` does. The first value of a setting is not logged as a change.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Document** in the README, and commit: `Publish the inverter's settings by name`

### Task 6: Watch the settings area

**Files:** Modify `internal/deye/settings.go`, `client.go`, `internal/exporter/settings.go`, `exporter.go`, the fakes in `exporter_test.go` and `firmware_test.go`, `README.md`, `CLAUDE.md`. Test both `settings_test.go` files.

**Interfaces:**
- Consumes: `Profile.Settings` for names.
- Produces:

```go
Profile.SettingsArea     [][2]int
Profile.LiveInSettings   [][2]int // ranges inside the area that are measurements
func (p Profile) WatchedRegisters() []int
func (c *SnapshotClient) Settings(ctx context.Context) (map[int]uint16, error) // one attempt; closes on error
type SettingsSource interface { Settings(context.Context) (map[int]uint16, error) } // part of InverterSource
func (e *Exporter) refreshSettings(ctx context.Context, source SettingsSource, logger *slog.Logger)
```

- Metrics: `deye_inverter_setting_register{register="0x0146"}` with the raw value, and `deye_inverter_settings_last_read_timestamp_seconds`.

| | `SettingsArea` | `LiveInSettings` | Watched |
| --- | --- | --- | --- |
| Single-phase | `0x00C8`-`0x015E` | `0x0138`-`0x0143` | 139 |
| Three-phase HV | `0x003C`-`0x01C1` | `0x003E`-`0x0040`, `0x00D2`-`0x00DF` | 373 |

- [ ] **Step 1: Write the failing tests.**

```go
func TestWatchedRegisters(t *testing.T) // counts 139 and 373; 0x0146 in, 0x013D out; 0x0003-0x0007 (serial) out

func TestSettingsReadInChunks(t *testing.T) // 2 reads single-phase, 4 three-phase, none above 100

func TestSettingsAreaIsReadEveryFiveMinutes(t *testing.T)
// polls every 5 s for 11 minutes while nothing changes: 2 reads at the start (value and
// confirmation), then 1 per interval, 4 in total.

func TestRegisterChangeNeedsASecondRead(t *testing.T)
// 0x0146 from 9728 to 9729: published after the confirming read on the next poll; one log line with
// the register, setting="external_meter", and both values. 0x00E6 from 60 to 80: the same without a
// setting name. A single odd read changes nothing.

func TestARestlessRegisterDoesNotCauseMoreReads(t *testing.T)
// a register that differs at every read: at most 2 reads per interval, the last confirmed value stays.

func TestFailedSettingsReadLeavesThePollAlone(t *testing.T)
// error on every settings read: deye_up 1, polls_total success, all other series present; the
// registers keep their values, the timestamp stops, and the next read is one interval later.

func TestSettingsAndFirmwareAreNotReadInTheSamePoll(t *testing.T)
```

- [ ] **Step 2: Run them.** Expected: they do not compile.
- [ ] **Step 3: Implement.** Call `refreshSettings` at the end of a successful `Poll`, skipped when this poll read the firmware. The log line carries the setting's name when a `Setting` uses the register, because a name can cover only some of its bits.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Document.** README: both metrics, and that every setting of the inverter becomes visible to anyone who can read `/metrics`. CLAUDE.md: the settings read shares the poll goroutine and must stay outside the snapshot.
- [ ] **Step 6: Commit:** `Record every change in the inverter's settings area`

### Task 7: Prove it

**Files:** none in the repository.

- [ ] **Step 1: Deliberate bugs.** In a scratch copy, break each rule once: ignore a missing register, drop the mask, swap the port values, accept a change after one read, read settings inside the snapshot, drop optional registers after an outage. Expected: at least one named test fails for each.
- [ ] **Step 2: Race tests in the CI image** (command in `CLAUDE.md`). Expected: pass.
- [ ] **Step 3: Live comparison, read-only,** next to the deployed exporters on the three units, under one minute each. Expected: only metrics named in the spec appear or disappear, and every remaining value agrees. Report polls the deployed exporters lost.
- [ ] **Step 4: Privacy.** Search `git log -p origin/main..HEAD` for real addresses, serials and site names. Expected: none.
- [ ] **Step 5: Report to the owner** and ask before pushing.
