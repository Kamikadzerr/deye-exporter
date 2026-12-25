# Adapt to the inverter's settings, record their changes, and publish the dashboards

Status: reviewed by the owner on 2026-12-25, with two changes: the detail dashboard keeps Grafana's v2
format, and the generator script may stay local. Parts 1 and 2 are built; the dashboards are not.

## Why

The owner uses this monitoring for historic data and for troubleshooting, and wants to share it
with other people who own Deye inverters. Three things follow:

- **Stored values must be right.** A wrong value in the history cannot be told from a real one later.
- **A change of settings must leave a trace.** When a setting was changed on a live 16 kW unit, one
  sensor's reading fell to 0 W and looked like a real measurement. Nothing recorded the change.
- **It must behave on inverters we have never seen**, with settings nobody has documented.

## Goals

1. The exporter uses what the inverter reports about itself to decide which metrics apply.
2. Every settings change is visible in the history, including settings we cannot name.
3. The dashboards live in this repository, contain no private data, and work for other people on
   VictoriaMetrics and on Prometheus.

## Non-goals

- Writing to the inverter. Only function `0x03` is used, as today.
- New inverter families, such as low-voltage three-phase.
- Decoding alert codes into text, or alerting.
- Correcting history that is already stored.

## What would make this a failure

- A real reading disappears because the exporter guessed that it does not apply.
- A failed settings read stops or delays the normal metrics.
- Anything that identifies the owner's sites reaches this public repository.

## Approaches considered

| | What it does | Trade-off |
| --- | --- | --- |
| A. Known settings only | Read the settings we understand, use them, publish them by name | Small and readable, but blind to every other setting |
| **B. Known settings, and watch the rest (chosen by the owner)** | A, plus a regular read of the whole settings area that records any change | Also catches undocumented settings; adds a few hundred nearly constant series |
| C. Publish everything, dashboards decide | The exporter hides nothing | Every user needs our dashboard logic, and misleading values stay in the history |

Evidence for B: in eight readings of a 16 kW unit over one evening, 3 of 151 registers in the
settings area changed. Two are live battery values. The third was the setting described above.

## Two rules that protect the history

1. A metric is left out only when the inverter or the user says it does not apply, never because it
   reads zero.
2. If a setting cannot be read, or has a value we do not know, the metric stays.

## Part 1: rules driven by settings

These settings are read in the same snapshot as the values they affect, so that a value and its
rule always belong together. Extending existing blocks covers them, with no extra request:
`0x0138`-`0x0143` grows to `0x0146` on single-phase, and `0x0062`-`0x0078` grows to `0x0092` on
three-phase. Everything else is already read. All three live units answer these registers.

**An inverter that does not answer the added registers must keep all its metrics.** A snapshot
fails as a whole, so the added parts are optional, each on its own. If three polls fail because of
one part, the exporter goes on without that part, logs one warning, and tries it again every five
minutes. Once an inverter has answered a part, it is never dropped: one of them holds the power
step, and losing it in a short outage could store values at the wrong scale. The same applies to
`0x0118`-`0x011E`, which the L2 commit added, and to `0x0036`-`0x003E`, already released.

| Subject | Single-phase | Three-phase HV | Behaviour |
| --- | --- | --- | --- |
| Grid connection | `0x00C2`: 0 open, 1 closed | `0x0228` bit 2 | New metric `deye_grid_connected`, 1 or 0 |
| Generator port | `0x00EB`: 0 generator, 1 smart load, 2 micro-inverter | `0x0085`, same values | At 1, publish the power as `deye_smart_load_power` instead of `deye_micro_inverter_power` |
| Battery control | `0x00D5`: 0 by voltage, 1 by percentage, 2 no battery | `0x006F`, same values | At 0, leave out the three SOC limits. At 2, leave out all `deye_battery_*`, `deye_bms_*` and battery energy metrics that come from the inverter |
| External meter | `0x0146` bit 0 on, and warning W04 (`0x0065` bit 3) | none: no equivalent setting is known | While both are set, leave out `deye_external_ct_power` |
| Second live wire | `0x011E`, and no voltage in `0x0097` and `0x009B` | not needed | Leave out `l2` |
| Solar inputs | user option only | number of inputs in `0x0016`, and user option | Leave out inputs above that number |

### Solar option

No setting says that no panels are connected, so the user says it: `-pv-strings`, with the matching
`DEYE_PV_STRINGS`.

- `auto` (default): all inputs the inverter reports having, or all inputs in the catalog when the
  number is unknown.
- `none`: no `deye_pv_*` series and no solar production counters.
- a list such as `1,2`: only these inputs. A number the profile does not have is a startup error.

In `auto`, an input that was left out but reads power above zero is published from then on, with a
warning in the log. The reported number of inputs is verified on one unit only.

## Part 2: settings history

**Named settings.** `deye_inverter_setting_info{setting, value} 1`, in the style of
`deye_inverter_firmware_info`. A change ends one series and starts another. All of them come from
the snapshot, so they do not depend on the watched registers below.

| `setting` | Single-phase | Three-phase HV | `value` |
| --- | --- | --- | --- |
| `grid_type` | `0x011E` | - | 0 `single_phase`, 1 `split_phase`, 2 `three_phase_120_208`, 3 `single_phase_120` |
| `power_step` | `0x0036` | - | 1 `1w`, 10 `10w` |
| `battery_type` | `0x00C8` | `0x0062` | 0 `lead_acid`, 1 `lithium` |
| `battery_control` | `0x00D5` | `0x006F` | 0 `voltage`, 1 `percentage`, 2 `no_battery` |
| `generator_port` | `0x00EB` | `0x0085` | 0 `generator`, 1 `smart_load`, 2 `micro_inverter` |
| `work_mode` | `0x00F4` | `0x008E` | 0 `selling_first`, 1 `zero_export_to_load`, 2 `zero_export_to_ct` |
| `solar_sell` | `0x00F7` | `0x0091` | 0 `off`, 1 `on` |
| `time_of_use` | `0x00F8` bit 0 | `0x0092` bit 0 | 0 `off`, 1 `on` |
| `external_meter` | `0x0146` bit 0 | - | 0 `off`, 1 `on` |

A value we do not know is published as its number. A new value is published after two snapshots in
a row agree on it, because an inverter that restarts can answer with garbage. Numeric limits that
are already metrics, such as the SOC limits and the charge current, are not repeated.

**Watched registers.** `deye_inverter_setting_register{register="0x0146"} 9729`. The raw number is
the sample value and not a label, so a register that changes often costs nothing extra.

| | Range | Left out | Series |
| --- | --- | --- | --- |
| Single-phase | `0x00C8`-`0x015E` | `0x0138`-`0x0143`, live battery values | 139 |
| Three-phase HV | `0x003C`-`0x01C1` | `0x003E`-`0x0040`, the clock; `0x00D2`-`0x00DF`, live battery values | 373 |

- The area is read at startup and every five minutes, outside the snapshot, on the poll loop's own
  goroutine, one block of up to 100 registers per poll. A failed read never fails a poll or changes
  `deye_up`. It keeps the last known values and is tried again on the next poll. After three
  failures in a row the round goes on with the next block, and the failed one gets one try per
  round until it answers.
- Here too, a changed value counts only after a second read gives the same value, with no failed
  poll in between.
- The list of live registers left out for three-phase is a first version, based on two readings. This
  does not hold up the release: a live register that slipped in only adds noise to the
  settings-changes panel and the log. The list is trimmed after the first day in use.
- Every accepted change is logged once with the register, the name if known, and both values.
- `deye_inverter_settings_last_read_timestamp_seconds` shows how fresh the settings are.
- The identity block with the serial number is not in these ranges. The documents list no password
  or PIN in them. The README tells users that all their settings become visible in the metrics.

## Part 3: dashboards in this repository

The three dashboards move to `dashboards/`, with a short README on importing them. This repository
becomes their only source, and the JSON files are edited directly. The script that once generated the
panels is not needed for this. It may stay on the owner's computer and is not published.

Releases get version tags, starting with `v0.2.0`. The deployment names one version and uses both
the image and the dashboards of that version, instead of `latest`, so the two always match.

**Changes to the panels**

- Grid state uses `deye_grid_connected` and tells "no grid" from "grid present, not connected". For
  dates before that metric existed, it falls back to the present voltage rule.
- New: firmware history, settings changes (name or register, old value, new value, time), and smart
  load power where the port is used that way.
- Solar panels say "Not installed" when there are no solar series.
- The battery time estimate shows nothing when the battery is not managed by percentage.
- Two descriptions that mention split-phase units are corrected.

**Working for other people**

- The data source becomes a choice on the dashboard, of the type Prometheus. VictoriaMetrics works
  through that type too. The owner's deployment gets one such data source next to the present one.
- The dashboards keep their present formats, and the README states what each one needs:

  | Dashboard | Format | Grafana |
  | --- | --- | --- |
  | Inverter detail | v2 (`dashboard.grafana.app/v2`) | 13 or newer |
  | Fleet, Exporter health | classic | the oldest version that passes the import test below |

- All queries use plain PromQL. One panel, the battery time estimate, uses VictoriaMetrics-only
  functions today and is rewritten.
- The README also states the `site` and `job` labels the dashboards expect, with a scrape example that
  uses invented names.

**No private data**

The current files were checked: no addresses, email addresses, site names, serial numbers or saved
selections. To keep it that way:

- A test in CI fails on an IP address outside the documentation range, an email address, a URL that
  is not on a short list, eight or more digits in a row, a saved variable selection, an author or
  edit record, embedded query results, or a query with a fixed `site` or `instance`.
- Site names cannot be listed in a public test without publishing them. The same check therefore
  also reads an untracked file of private words when it exists, and the owner runs it before a commit.
- The files are added as new files. The private repository's history is not brought along.
- Screenshots use invented data only.

**Licence**

The repository has no licence, so nobody may formally reuse it. The owner chose Apache-2.0, which is
also the licence of the project that the register profile comes from. One source of the metric catalog,
`adinetech/deye-prometheus`, has no licence itself. The owner should ask its author for consent, or
accept that this point stays open.

## Existing dashboards and history

- No existing metric or label is renamed. `deye_smart_load_power`, `deye_grid_connected` and the
  settings metrics are new names.
- A metric that no longer applies stops. Its old values stay in the history.
- Order of release: exporter first, then dashboards.

## Verification

- Tests first for each rule, for the unknown-value case and for the missing-register case, followed
  by deliberate bugs that the tests must catch.
- A read-only live run next to the deployed exporters on all three units. Only the metrics named in
  this document may appear or disappear. The loggers accept a second client, but earlier test runs
  cost the deployed exporter one poll, so each run stays under a minute.
- The dashboards are imported into a fresh Grafana 13 with Prometheus and with VictoriaMetrics, using
  invented data. Every query must run without an error on both. The two classic ones are also
  imported into Grafana 12 and 11 to find their oldest working version.
- The privacy check reads both formats.

**What is known today**

| Fact | Status |
| --- | --- |
| Grid relay, single-phase | Read 0 on an 8 kW unit without grid and 1 on a 16 kW unit with grid |
| Grid relay, three-phase | Bit 2 is set on a 30 kW unit with grid. Not seen without grid |
| Generator port 0, battery control 1 | Read on all three units. The other values rest on Deye's documents |
| External meter and W04 | Seen on the 16 kW unit: the reading fell to 0 when both appeared |
| Three-phase settings area is quiet | Two readings 25 seconds apart. Checked again after the first day in use |

## Delivery

Four steps, each its own pull request and each usable alone:

1. Rules and named settings, `deye_grid_connected`, and the solar option.
2. Watched registers.
3. Dashboards with the privacy check.
4. Deployment, and the switch of the deployment repository to these dashboards.

Pushing, merging and deploying each need the owner's word.

## Left to the builder

- How the rules are expressed in the profiles, as long as they stay in one place and are tested per
  profile. The existing `GridTypesWithoutL2` can be folded in.
- The file layout of the check and of the private word list.
- The look of the new panels.
