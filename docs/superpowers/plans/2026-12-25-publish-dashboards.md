# Publish the Dashboards: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Anyone with a Deye inverter can import the three dashboards from this repository, and nothing private can slip into them.

**Architecture:** The dashboards are JSON files in `dashboards/`. A small Go package, `internal/dashboards`, checks them in the normal `go test` run: no private data, plain PromQL only, and every metric they use exists in the exporter. An import test runs them in real Grafana versions.

**Tech Stack:** Grafana dashboards (classic and v2), PromQL, Go stdlib tests, Docker Compose for the import test.

**Spec:** `docs/superpowers/specs/2026-12-25-adapt-to-inverter-settings-design.md` (part 3). Needs the finished plan `2026-12-25-adapt-exporter-to-settings.md` for its metric names.

## Global Constraints

- The dashboards keep their formats: `deye-inverter-detail.json` is v2 (`dashboard.grafana.app/v2`, Grafana 13 or newer); `deye-fleet.json` and `deye-exporter-health.json` are classic.
- The dashboard uids stay: `deye-solar-exporter`, `deye-fleet`, `deye-exporter-health`.
- Data source type `prometheus`, chosen on the dashboard. Plain PromQL only.
- No private data in files, tests, screenshots or commit messages. The private repository's history is not brought along, and the generator script is not published.
- A panel that needs a metric from before this release must still work for older dates.
- Grafana's `state-timeline` ignores value mappings when `color.mode` is `thresholds`. Keep `fixed` there.
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.
- Do not push, open a pull request, merge, tag or deploy without the owner's word.

## Review Focus

1. A dashboard saved from a live Grafana brings back the selected site, the author and query results (Task 1).
2. Dates before this release have no `deye_grid_connected`: the grid state must fall back, not go blank (Task 3).
3. A site without solar inputs has no `deye_pv_*` series: sums must not blank the power flow or the state timeline (Task 3).
4. A user whose scrape config has another job name sees empty panels: the README must name the labels (Task 4).
5. A single inverter without a `site` label (Task 4).

---

### Task 1: Privacy check and the files

**Files:** Create `internal/dashboards/check.go`, `check_test.go`, and `dashboards/deye-fleet.json`, `deye-inverter-detail.json`, `deye-exporter-health.json` (copied from the owner's deployment repository). Modify `.gitignore`, `.dockerignore`.

**Interfaces:**
- Produces: `func Problems(content []byte, privateWords []string) []string`, one line per finding with the JSON path; `func Queries(content []byte) ([]string, error)`, all `expr` values of either format.

- [ ] **Step 1: Write the failing tests.** `TestProblemsFindsPrivateData` takes a clean minimal dashboard in each format and plants one problem per case:

| Planted | Finding |
| --- | --- |
| `10.1.2.3` in a description | IP address (`192.0.2.0/24`, `127.0.0.1` and `0.0.0.0` are allowed) |
| `someone@example.org` | email address |
| `https://grafana.internal/x` | URL (allowed hosts: `grafana.com`, `github.com`) |
| `12345678` in a title | eight or more digits in a row |
| variable `current` with `site-a` | saved selection (allowed: empty, `All`, `$__all`, `0`) |
| `createdBy`, `updatedBy`, a numeric `id` at the top level | author or edit record |
| `snapshotData` | embedded query results |
| `deye_up{site="site-a"}`, `{instance=~"a.*"}` | fixed `site` or `instance` (allowed: a value starting with `$`) |
| private word `lighthouse` in `The Lighthouse` | private word, case-insensitive |

  `TestPublishedDashboardsAreClean` runs `Problems` over `../../dashboards/*.json` and fails when it finds fewer than three files. It adds the words of `../../.private-words`, one per line, when that file exists.
- [ ] **Step 2: Run them.** Expected: they do not compile.
- [ ] **Step 3: Implement**, copy the three files, and add `.private-words` to `.gitignore` and `dashboards` to `.dockerignore`.
- [ ] **Step 4: Run all tests.** Expected: pass. Then create a local `.private-words` with the owner's site names and run again. Expected: pass.
- [ ] **Step 5: Commit:** `Add the dashboards with a check for private data`

### Task 2: Plain PromQL and a data source choice

**Files:** Modify the three dashboards. Test `internal/dashboards/portability_test.go`.

- [ ] **Step 1: Write the failing tests.**

```go
func TestDashboardsLetTheUserChooseTheDataSource(t *testing.T)
// each file has a data source variable "datasource" of type prometheus, and every panel, query
// variable and annotation refers to it, except Grafana's own annotation source.

func TestQueriesArePlainPromQL(t *testing.T)
// no label_set, no "if" or "default" operator, no function outside the PromQL list.

func TestQueriesUseMetricsTheExporterHas(t *testing.T)
// every deye_* name is in a profile's catalog or in the list of the exporter's own metrics.
```

- [ ] **Step 2: Run them.** Expected: the first two fail.
- [ ] **Step 3: Change the dashboards.** The battery time estimate becomes `label_replace(<value> and on() (<condition>), "estimate", "TO FULL", "", "")`, joined with `or` in the present order. Compare its results with the old query on the live database, read-only, for the three sites while charging and discharging. Expected: equal values.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Commit:** `Make the dashboards work with any Prometheus data source`

### Task 3: Panels for what the exporter now knows

**Files:** Modify `deye-inverter-detail.json`, `deye-fleet.json`. Test `internal/dashboards/panels_test.go`.

- [ ] **Step 1: Write the failing test** `TestPanelsUseTheNewMetrics`: the detail dashboard queries `deye_grid_connected`, `deye_inverter_firmware_info`, `deye_inverter_setting_info`, `deye_inverter_setting_register` and `deye_smart_load_power`; every query with `deye_grid_connected` also contains `or vector(1)`; every `sum(deye_pv_power...)` in a power-flow or timeline panel is followed by `or vector(0)`.
- [ ] **Step 2: Run it.** Expected: fail.
- [ ] **Step 3: Change the panels.**

| Panel | Change |
| --- | --- |
| Grid (detail and fleet) | With `C = (max(deye_grid_connected{...}) or vector(1))` and `S` the present state 1-3: `online * (S * C + 4 * (1 - C))`. New mapping `4`: `GRID PRESENT · NOT CONNECTED`, yellow |
| Solar tiles and string panels | `noValue`: `Not installed` |
| Battery ETA | `noValue`: `Not available`; the estimate needs `deye_battery_shutdown_soc` to exist |
| Generator tile, new Smart load tile | Generator as now; Smart load shows `deye_smart_load_power`, `noValue`: `Not used` |
| New row "Changes" | State timeline "Firmware" (`deye_inverter_firmware_info`, legend `{{component}} {{version}}`); state timeline "Settings" (`deye_inverter_setting_info`, legend `{{setting}}: {{value}}`); state timeline "Other registers": `deye_inverter_setting_register{...} and on (site, register) (changes(deye_inverter_setting_register{...}[$__range] @ end()) > 0)`, legend `{{register}}`, value shown on the band |
| Grid Voltage, Load Voltage | Descriptions: "One series per live wire or phase." and "Single-phase units report one output voltage, labelled combined." |

  Each row still tiles to 24 columns, and no present query is lost.
- [ ] **Step 4: Run all tests.** Expected: pass.
- [ ] **Step 5: Commit:** `Show grid connection, firmware and settings changes`

### Task 4: Licence and instructions

**Files:** Create `LICENSE` (the unchanged Apache-2.0 text from apache.org), `dashboards/README.md`. Modify `README.md`.

- [ ] **Step 1: Write `dashboards/README.md`:** what each dashboard answers; the Grafana versions; import by hand and by provisioning; the labels `job="deye-exporter"` and `site`, with a scrape example for one and for two inverters named `site-a` and `site-b` at `192.0.2.10` and `192.0.2.11`; that the metrics show all inverter settings to anyone who can open them.
- [ ] **Step 2: Update `README.md`:** link the dashboards, add a licence section, and keep the source acknowledgements.
- [ ] **Step 3: Commit:** `License the project under Apache-2.0 and explain the dashboards`

The owner decides separately whether to ask the author of `adinetech/deye-prometheus`, which has no licence, for consent.

### Task 5: Import test

**Files:** Create `dashboards/verify/compose.yaml`, `dashboards/verify/verify.sh`, `dashboards/verify/sample.prom` (invented values for a single-phase site `site-a` and a three-phase site `site-b`, including one settings change and one firmware change).

- [ ] **Step 1: Write `verify.sh <grafana-version>`.** It starts Grafana, Prometheus and VictoriaMetrics on local ports with the sample data, imports each dashboard through the API, sends every query through Grafana's query API to both data sources for both sites, prints a line per failure, removes its own containers, and exits non-zero on any failure.
- [ ] **Step 2: Prove that it can fail:** break one query in a scratch copy. Expected: a non-zero exit that names the panel.
- [ ] **Step 3: Run it** for Grafana 13 (all three), then 12 and 11 (the two classic ones). Expected on 13: no failure. Write the oldest passing version into `dashboards/README.md`.
- [ ] **Step 4: Look at each dashboard once** in Grafana 13 with the sample data, and fix what reads badly.
- [ ] **Step 5: Commit:** `Test importing the dashboards into real Grafana versions`

### Task 6: Release and deploy

Each step waits for the owner's word.

- [ ] **Step 1:** Push and open the pull request. After the merge, tag `v0.2.0`; CI builds the image for the tag.
- [ ] **Step 2:** In the deployment repository, on a local branch: pin the image to `v0.2.0`, replace its dashboards with the files of that tag, add a Prometheus-type data source for the present VictoriaMetrics next to the old one, set `DEYE_PV_STRINGS=none` for the sites without panels, and update its notes on where the dashboards come from.
- [ ] **Step 3:** Back up the server's settings, roll out the exporters one at a time with the check used on 2026-12-25, then the dashboards. Expected: only metrics named in the spec appear or disappear, and no panel shows an error.
- [ ] **Step 4:** After one day, list the registers that changed most, and move live ones to `LiveInSettings`.
