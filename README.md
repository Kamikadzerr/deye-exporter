# Deye Solar Exporter

A read-only Prometheus exporter for Deye hybrid inverters, reached either through a Solarman V5 data logger (TCP 8899) or through a Modbus TCP gateway wired to the inverter's RS485 port (TCP 502). It supports low-voltage single-phase and high-voltage three-phase models, detects which is attached, exposes their measurements as `deye_*` metrics, and adds exporter health metrics.

One exporter process monitors one inverter using Modbus slave ID 1. Run several to monitor several inverters.

Multi-arch images (linux/amd64, linux/arm64) are published to Docker Hub as [`kamikadzerr/deye-exporter`](https://hub.docker.com/r/kamikadzerr/deye-exporter). The VictoriaMetrics + Grafana stack and the dashboards that consume these metrics live in a separate deployment repository.

## Behavior

- Reads holding registers only. No write API or register-write code is used.
- Reads all register blocks into one logical snapshot. A failed or short block discards the entire snapshot and retries it from the beginning.
- Keeps a bounded three-sample buffer with the default timings. Instantaneous electrical measurements are averaged; energy, alert, and time-of-use values use the newest buffered sample.
- Removes stale samples from Prometheus and deletes their buffer state after 30 seconds. The remaining last-update state is deleted after 45 seconds.
- With the `solarman` transport, discovers the logger serial from `http://<inverter-host>/status.html` when `DEYE_LOGGER_SERIAL` is empty. The `modbus-tcp` transport needs no serial and makes no HTTP request.
- Publishes inverter/BMS battery capacity and operating limits so the dashboard can estimate time to full or runtime to the configured shutdown SOC. A manually configured kWh capacity remains available as a compatibility fallback.
- Exposes `GET /metrics`, `GET /-/healthy`, and `GET /-/ready` on port 9105.

`/-/healthy` reports that the HTTP process is running. `/-/ready` returns 200 only after a successful complete inverter snapshot, and returns 503 once that data goes stale (older than `-metric-expiration`). It deliberately tolerates individual failed polls while the data is still fresh, so a brief logger hiccup does not pull the exporter out of service; use `deye_up` for the instantaneous poll result.

## Quick start

Put the settings in an env file so the status-page password stays out of shell history:

```sh
cat > deye.env <<'EOF'
DEYE_INVERTER_HOST=192.0.2.10
# Optional: set the logger serial to skip status-page discovery.
DEYE_LOGGER_SERIAL=
DEYE_HTTP_USER=admin
DEYE_HTTP_PASSWORD=admin
EOF

docker run -d --name deye-exporter --restart unless-stopped \
  --env-file deye.env \
  -p 127.0.0.1:9105:9105 \
  kamikadzerr/deye-exporter:latest
```

Metrics appear at `http://127.0.0.1:9105/metrics` roughly `DEYE_VALIDATION_DELAY` (15 s by default) after start, once the sample buffer is full. The exporter itself has no authentication, so publish its port on loopback or a trusted network only.

## Transports

| Transport | Talks to | Port | Notes |
| --- | --- | --- | --- |
| `solarman` (default) | A Solarman V5 data logger plugged into the inverter | 8899 | Needs the logger serial, set or discovered from the logger's status page. |
| `modbus-tcp` | A Modbus TCP gateway (for example an RS485-to-Ethernet adapter) on the inverter's Modbus port | 502 | No serial, no HTTP. Reads slave ID 1. |

Both transports issue only Modbus function `0x03` (read holding registers), in the same chunks
of at most 100 registers, and feed the same profile detection and decoding, so metrics are
identical whichever path a site uses. Switch with `DEYE_TRANSPORT=modbus-tcp`; the port follows
unless you set it.

```sh
docker run -d --name deye-exporter-gateway --restart unless-stopped \
  -e DEYE_INVERTER_HOST=192.0.2.20 -e DEYE_TRANSPORT=modbus-tcp \
  -p 127.0.0.1:9107:9105 \
  kamikadzerr/deye-exporter:latest
```

A Modbus TCP reply does not repeat the register address it answers, so the reader matches
every reply on transaction ID, unit, function and byte count, and reconnects after any error
rather than risk reading a late reply as the answer to the next request.

## Register profiles

One exporter process reads one inverter using one register profile. The profile decides
both which registers are read and how they are scaled.

| Profile | Hardware | Device type (`0x0000`) | Rated power |
| --- | --- | --- | --- |
| `single-phase` | low-voltage single-phase hybrid, SUN-*-SG04LP1 family | `0x0003`, `0x0300` | below 12 kW |
| `single-phase-12-16k` | low-voltage single-phase hybrid, SUN-12/14/16K-SG01LP1 class | `0x0003`, `0x0300` | 12 kW and above |
| `three-phase-hv` | high-voltage three-phase hybrid, SUN-*-SG01HP3 family | `0x0006`–`0x0008`, `0x0600`, `0x0601` | any |

The default, `-profile auto`, reads the inverter's device-type register `0x0000` at startup
and selects the matching profile. Naming a profile explicitly still works and is still
checked, so an override cannot silently decode the wrong machine.

The two single-phase profiles share a device type, so `0x0000` alone cannot tell them
apart. The larger units report grid, CT and load power in 10 W steps and battery current
in 0.1 A steps; read through the smaller units' map, those values come out ten times too
small and still look plausible. Auto-detection therefore also reads the rated power from
registers `0x0010`/`0x0011`. If the rating is unreadable, it falls back to `single-phase`
and logs a warning. A forced profile that contradicts a readable rating is rejected:

```text
inverter is rated 16000 W, but profile "single-phase" covers below 12000 W; its power and
current registers would be read at the wrong scale. Use -profile auto or a matching profile
```

The rating only sets the default. Most units state the step of their power registers in
register `0x0036`, 1 W or 10 W, and the exporter follows that in every snapshot, whatever the
rating: some 10 kW units use 10 W steps, and a firmware update can change the step of an
existing unit. If yours reads wrong anyway, compare grid voltage × grid current with
`deye_total_grid_power` and please report a factor of ten.

The PV power, voltage and current registers of `single-phase-12-16k` keep the smaller
units' scale. They are not yet verified on a unit with panels connected.

`single-phase-12-16k` does not publish `deye_dc_temperature`. On the verified 16 kW unit,
its register `0x005A` reads a constant −50.5 °C, and Deye Cloud shows the same value. No
other register in `0x0000`–`0x031F` carries a DC-side temperature. A newer firmware may
report it.

The `single-phase-12-16k` scales and the missing DC temperature were checked on one 16 kW
unit with this firmware: control board `0x9028`/`0x1727` (registers `0x000D`/`0x000B`),
comm board `0xC382` (`0x000E`), protocol `0x0201` (`0x0002`). Deye has changed register
scales between firmware releases before. After a firmware update, compare grid voltage ×
grid current with `deye_total_grid_power` again.

**Picking the wrong profile does not fail loudly on its own.** The register windows overlap
between models, so a mismatched profile reads every register successfully and publishes
values that look plausible and are entirely wrong — on a three-phase unit the single-phase
map lands in the settings region and reports things like a 10 Hz grid and a −100 °C battery.
That is why the check is not optional:

```text
inverter reports device type 0x0006 (high-voltage three-phase hybrid inverter),
which profile "single-phase" does not decode; every metric would be silently wrong.
Select a matching -profile
```

### Labels

Quantities measured per AC phase or per PV string are one metric with a label, not several
metric names. A single panel therefore renders one series on a single-phase installation, two
on a split-phase one and three on a three-phase one, with no profile-specific queries:

```promql
deye_grid_voltage{site="site-b"}     # phase="l1", "l2", "l3"
deye_grid_voltage{site="main"}       # phase="l1", and "l2" if split-phase
deye_pv_power{site="site-b"}         # string="1".."4"
```

`phase` is `l1`/`l2`/`l3`, or `combined` where the hardware reports one value for the whole
output rather than per phase (single-phase `deye_load_voltage`). `string` is the MPPT index.

`deye_inverter_info` is a constant-1 series carrying identity — `profile`, `device_type`,
`device_class`, and where the hardware supplies them `rated_power_watts`, `phases`, `mppts`,
`firmware_control`, `firmware_comm`. Fields a model does not expose are omitted rather than
published as zero, so a missing label means "unknown", never "zero watts". Join it onto
other metrics with `* on(instance) group_left(...)`.

`deye_inverter_firmware_info{component, version}` is a constant-1 series per firmware version,
on every profile. It is read at startup and again every five minutes, so an update gives a new
`version` series and ends the old one, and the exporter logs `inverter firmware changed`. The
version is the raw register in hex, which can differ from what Deye Cloud or the LCD shows:

| `component` | Single-phase | Three-phase |
| --- | --- | --- |
| `control_board` | `0x000D` | `0x000F` |
| `control_board_field2` | `0x000C` | `0x000E` |
| `control_board_auxiliary` | `0x000B` | `0x000B` |
| `comm_board` | `0x000E` | `0x0012` |
| `comm_board_field2` | `0x000A` | `0x0011` |
| `auxiliary_mcu` | not reported | `0x000D` |

A component that reads as unset is omitted. When a read fails, the last known version stays.

On some units the version also selects a scale. On `single-phase-12-16k`, control board
firmware `0x9000` to `0x9026` reports `deye_battery_current` in 0.01 A instead of 0.1 A.

On three-phase units, from control board firmware `0x1098` on, every energy counter
(`deye_daily_*` and `deye_total_*` in kWh) counts whole kWh instead of 0.1 kWh, in the same
registers.

The exporter picks the scale from the running firmware and
checks it again after any failed poll, before it records the next reading, so an update or a
downgrade does not put a tenfold step into the counters. Until it can read the version it
leaves out the series that depend on it and publishes everything else.

To detect updates, use this metric and not the `firmware_control` and `firmware_comm` labels of
`deye_inverter_info`: those are read once at startup, exist only on three-phase units, and hold
`0x000D` and `0x0011`, which stayed the same on a 30 kW unit while `0x000F` and `0x0012` changed.

The exporter does not set the `site` label. Attach it per scrape target in your Prometheus or
VictoriaMetrics scrape config.

### Settings

`deye_inverter_setting_info{setting, value}` is a constant-1 series for each setting the exporter
knows by name: `grid_type`, `power_step`, `battery_type`, `battery_control`, `generator_port`,
`work_mode`, `solar_sell`, `time_of_use` and `external_meter`, where the model has them. A change
ends one series and starts another, and is logged. A value counts after two polls in a row agree
on it, because an inverter that restarts can answer with garbage. A value without a name is shown
as its number.

`deye_inverter_setting_register{register}` is the raw value of every register in the inverter's
settings area (139 on single-phase, 373 on three-phase), so that a change of a setting without a
name is recorded too. The area is read at startup and every five minutes, one block of up to 100
registers per poll, and a change counts after a second read confirms it. A block that your model
does not answer is reported once in the log and has no series; the others are recorded.
`deye_inverter_settings_last_read_timestamp_seconds` shows how fresh the values are. To find what
changed:

```promql
changes(deye_inverter_setting_register[1d]) > 0
```

All settings of the inverter are visible to anyone who can open `/metrics`.

### What is left out, and why

The exporter reads the inverter's settings with every snapshot and leaves out what the inverter
says does not apply. A value that reads zero is never the reason. If a setting cannot be read, or
has an unknown value, the metric stays. The log says when a rule starts or stops leaving metrics
out, and why.

| Setting | Value | Effect |
| --- | --- | --- |
| Grid Type (single-phase) | one live wire, and no voltage on L2 | no `l2` series |
| Generator port | smart load | `deye_smart_load_power` instead of `deye_micro_inverter_power` |
| Battery control | by voltage | no `deye_battery_shutdown_soc`, `deye_battery_restart_soc` or `deye_battery_low_soc` |
| Battery control | no battery | no `deye_battery_*`, `deye_bms_*` or battery energy metrics from the inverter |
| Number of solar inputs (three-phase) | fewer than the catalog has | no `deye_pv_*` series for the others, until one produces power |
| Ex_MeterCT (single-phase) | on, with warning W04 | no `deye_external_ct_power`: the meter it is read from does not answer |

Some models or firmware versions do not answer all of these settings. The exporter notices this in
the first polls: three polls fail for each missing group of settings, a warning names the
registers, and polling goes on without them. They are tried again every five minutes.

No setting says that no panels are connected, so say it with `DEYE_PV_STRINGS`. With `none`, the
`deye_pv_*` series, `deye_daily_production` and `deye_total_production` are not published.

`deye_grid_connected` is the state of the inverter's grid relay. It is also 0 while the grid is
present but the inverter has not connected to it.

### Running more than one inverter

Run one exporter per inverter and scrape them as separate targets. Each container listens on
9105 internally; publish them on different host ports. The profile is detected per unit, so
single-phase and three-phase inverters can share one scrape job. Give each target its own
`site` label so they are distinguishable in queries and dashboards:

```yaml
scrape_configs:
  - job_name: deye-exporter
    static_configs:
      - targets: [deye-exporter-a:9105]
        labels: {site: main}
      - targets: [deye-exporter-b:9105]
        labels: {site: site-b}
```

## Configuration

Every command-line flag has a matching `DEYE_*` environment variable. Flags take precedence over environment values.

| Flag | Environment variable | Default | Description |
| --- | --- | --- | --- |
| `-inverter-host` | `DEYE_INVERTER_HOST` | required | Solarman logger or Modbus TCP gateway host or IP |
| `-transport` | `DEYE_TRANSPORT` | `solarman` | `solarman` for a Solarman V5 data logger, `modbus-tcp` for a Modbus TCP gateway |
| `-profile` | `DEYE_PROFILE` | `auto` | Register profile, or `auto` to detect from the device |
| `-inverter-port` | `DEYE_INVERTER_PORT` | `8899` / `502` | Inverter TCP port; defaults to 8899 for `solarman` and 502 for `modbus-tcp` |
| `-logger-serial` | `DEYE_LOGGER_SERIAL` | empty | Logger serial (`solarman` only); empty enables HTTP discovery |
| `-battery-capacity-kwh` | `DEYE_BATTERY_CAPACITY_KWH` | `0` | Usable battery capacity in kWh for ETA calculations; zero omits the metric |
| `-pv-strings` | `DEYE_PV_STRINGS` | `auto` | Solar inputs with panels: `none`, a list such as `1,2`, or `auto` for every input the inverter has |
| `-http-user` | `DEYE_HTTP_USER` | `admin` | Status-page username for serial discovery (`solarman` only) |
| `-http-password` | `DEYE_HTTP_PASSWORD` | `admin` | Status-page password for serial discovery (`solarman` only) |
| `-web-listen-address` | `DEYE_WEB_LISTEN_ADDRESS` | `:9105` | Exporter HTTP listen address |
| `-poll-interval` | `DEYE_POLL_INTERVAL` | `5s` | Interval between complete snapshots |
| `-request-timeout` | `DEYE_REQUEST_TIMEOUT` | `8s` | Solarman network timeout |
| `-poll-attempts` | `DEYE_POLL_ATTEMPTS` | `2` | Full-snapshot attempts |
| `-validation-delay` | `DEYE_VALIDATION_DELAY` | `15s` | Buffer validation window |
| `-metric-expiration` | `DEYE_METRIC_EXPIRATION` | `45s` | Full stale-state expiration |

Do not commit real device addresses, logger serials, or credentials.

## Exporter health metrics

- `deye_up`
- `deye_exporter_polls_total{result="success|error"}`
- `deye_exporter_poll_duration_seconds`
- `deye_exporter_last_success_timestamp_seconds`
- `deye_exporter_build_info{version,commit,build_date}`
- `deye_battery_capacity_kwh` when fallback usable capacity is configured
- Standard Go and process collector metrics

Battery configuration and live BMS limit metrics are read from the inverter without issuing
register writes:

- `deye_battery_capacity_ah` and `deye_battery_configured_capacity_ah`
- `deye_battery_shutdown_soc`, `deye_battery_low_soc`, and `deye_battery_restart_soc`
- `deye_battery_max_charge_current` and `deye_battery_max_discharge_current`
- `deye_bms_allowed_charge_current` and `deye_bms_allowed_discharge_current`
- `deye_bms_charge_voltage_limit` and `deye_bms_discharge_voltage_limit`

On three-phase high-voltage systems, effective capacity comes from the BMS-corrected
capacity register and may intentionally differ from the capacity configured in the inverter.

Inverter metric names and register interpretation live in [`internal/deye/catalog.go`](internal/deye/catalog.go) (single-phase), [`internal/deye/catalog_single_phase_12_16k.go`](internal/deye/catalog_single_phase_12_16k.go) (the scales that differ on 12 kW and larger single-phase units, and the metric they do not report) and [`internal/deye/catalog_three_phase.go`](internal/deye/catalog_three_phase.go) (three-phase).

## Local Go build and tests

Go 1.26 or later is required:

```sh
go test -race ./...
go vet ./...
go build ./cmd/deye-exporter
```

Example local run with automatic logger serial discovery:

```sh
go run ./cmd/deye-exporter -inverter-host 192.0.2.10
```

## Container builds

The Dockerfile builds on BuildKit's `$BUILDPLATFORM`, cross-compiles a static binary with `CGO_ENABLED=0`, `GOOS=$TARGETOS`, and `GOARCH=$TARGETARCH`, and copies it into a scratch image running as numeric user 65532.

Build the native architecture locally:

```sh
docker build -t deye-exporter:local .
```

Build metadata can be supplied with `VERSION`, `COMMIT`, and `BUILD_DATE` build arguments; they appear in `deye_exporter_build_info`.

## Published images

CI (`.github/workflows/ci.yml`) runs `go vet` and `go test -race` on every pull request and push, then builds a linux/amd64 + linux/arm64 OCI image index and the release archives for linux/amd64, linux/arm64 and linux/armv7. Pull requests build the image without pushing it. Pushes publish to [`kamikadzerr/deye-exporter`](https://hub.docker.com/r/kamikadzerr/deye-exporter):

| Event | Tags pushed |
| --- | --- |
| Push to `main` | `sha-<short commit>` |
| Push of an `X.Y.Z` tag | `X.Y.Z`, `latest`, `sha-<short commit>` |
| Push of a pre-release tag, such as `0.2.0-rc.1` | the tag name, `sha-<short commit>` |

`latest` is the stable release that was tagged last. A merge to `main` and a pre-release do not move it. CI builds the image only after the release archives pass their checks. Pin an `X.Y.Z` or `sha-*` tag where you need a fixed version. Docker selects the native variant on both amd64 and arm64 hosts.

## Releases

An exporter release is a tag `X.Y.Z`, with no `v` before the version. The image has the same tag. The release page on GitHub holds these files:

- `deye-exporter_<tag>_linux_amd64.tar.gz`
- `deye-exporter_<tag>_linux_arm64.tar.gz`
- `deye-exporter_<tag>_linux_armv7.tar.gz`
- `sha256sums.txt`

To use a binary without the image, download one archive and `sha256sums.txt`, check the archive, and unpack it. This example takes release `0.2.0` for linux/amd64:

```sh
curl -fLO https://github.com/Kamikadzerr/deye-exporter/releases/download/0.2.0/deye-exporter_0.2.0_linux_amd64.tar.gz
curl -fLO https://github.com/Kamikadzerr/deye-exporter/releases/download/0.2.0/sha256sums.txt
sha256sum -c --ignore-missing sha256sums.txt
tar -xzf deye-exporter_0.2.0_linux_amd64.tar.gz
```

Without `-f`, `curl` saves an error page under the archive's name. The archive holds the `deye-exporter` binary and `LICENSE`.

`deye_exporter_build_info` carries the tag, in the image and in a release binary. In a release binary, `build_date` is the commit time, so a build can be repeated.

GitHub generates the release notes from the pull requests merged since the highest exporter release that is not a pre-release. The first release has no earlier stable release, so GitHub chooses where its notes start. Two labels change them:

- `metrics-contract` lists a pull request first, as a change to metric names, labels or scales. Check dashboards and alerts against it.
- `dashboards` leaves a pull request out of the notes. Use it only for a pull request that changes only dashboards.

Cutting a release:

1. Merge the change to `main`.
2. Tag a commit on `main`: `git tag 0.2.0 <commit>`. CI rejects a tag that names a commit outside `main`. The tag check is part of the tagged commit, so tag only a commit that holds this workflow; an older commit runs the workflow that it holds.
3. Push the tag: `git push origin 0.2.0`. Pushing the tag publishes the image and the release, after CI has tested the commit. A stable tag also moves the image tag `latest`.

Tag versions in rising order, because `latest` follows the stable tag that was pushed last, and a tag for an older version moves it back. Wait for the run of one stable tag to finish before you push the next, because two runs at once race for `latest`.

A tag with a hyphen, such as `0.2.0-rc.1`, is a pre-release. A pre-release also pushes the image tag of its name, and it moves neither the image tag `latest` nor the release that GitHub marks "Latest".

A cancelled run can leave a draft release; a rerun then uploads the missing files and fails until the owner publishes the draft on GitHub.

## License

This project is licensed under the [Apache License 2.0](LICENSE).

## Source acknowledgements

- [`adinetech/deye-prometheus`](https://github.com/adinetech/deye-prometheus) provided the metric catalog and decoding reference.
- [`StephanJoubert/home_assistant_solarman`](https://github.com/StephanJoubert/home_assistant_solarman) is the Apache-2.0 source of the underlying Deye hybrid register profile.
- [`ToWipf/deye-solar-exporter`](https://github.com/ToWipf/deye-solar-exporter) was reviewed for protocol and exporter behavior; no GPL source code is copied into this implementation.
- [`snowirbis/solarman`](https://github.com/snowirbis/solarman) v1.0.6 provides the read-only Solarman V5 transport used at runtime.
