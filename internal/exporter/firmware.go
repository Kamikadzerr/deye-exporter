package exporter

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

// firmwareRefreshInterval spaces the identity reads that watch for a firmware update. An
// update is a rare event, and each read shares the logger with the poll loop.
const firmwareRefreshInterval = 5 * time.Minute

// firmwareState holds the last known version of each component. It has no expiration: the
// versions of an inverter that stops answering are still the last ones it reported.
type firmwareState struct {
	info      *prometheus.GaugeVec
	versions  map[string]uint16
	published map[string]uint16
	checkedAt time.Time
	// confirmed is false until the versions are read, and again after a failed poll: the
	// outage may have been an update.
	confirmed bool
}

func newFirmwareState(registry *prometheus.Registry) firmwareState {
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_inverter_firmware_info",
		Help: "Firmware version of each inverter component as the raw register in hex; always 1.",
	}, []string{"component", "version"})
	registry.MustRegister(info)
	return firmwareState{info: info, published: make(map[string]uint16)}
}

// SetFirmware records the versions read from the inverter and decodes with the scales they
// call for from here on. The next scrape publishes them.
func (e *Exporter) SetFirmware(versions map[string]uint16) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.firmware.versions = maps.Clone(versions)
	e.firmware.checkedAt = now
	e.firmware.confirmed = true
	e.profile = e.catalog.ForFirmware(versions)
}

// decode turns a snapshot into values. While the firmware is unconfirmed it leaves out the
// series whose scale depends on it: a counter that pauses is harmless, but one reading at the
// wrong scale looks like a reset and corrupts every increase computed across it.
func (e *Exporter) decode(registers map[int]uint16) (map[string]float64, error) {
	e.mu.Lock()
	profile, confirmed := e.profile, e.firmware.confirmed
	e.mu.Unlock()
	values, err := deye.DecodeAll(profile, registers)
	if err != nil || confirmed {
		return values, err
	}
	for _, key := range profile.FirmwareScaledSeries() {
		delete(values, key)
	}
	return values, nil
}

// formatFirmware shows a version as the raw register, which is how Deye's own screens print
// it ("MAIN: 3102-1135-1D08"). Zero is a component that does not report one.
func formatFirmware(version uint16) string {
	if version == 0 {
		return ""
	}
	return fmt.Sprintf("0x%04X", version)
}

// FormatFirmware renders versions for the log the way the metric labels show them.
func FormatFirmware(versions map[string]uint16) map[string]string {
	formatted := make(map[string]string, len(versions))
	for component, version := range versions {
		formatted[component] = formatFirmware(version)
	}
	return formatted
}

// publishFirmware brings the info series in line with the recorded versions, touching only
// what changed. The caller holds e.mu.
func (e *Exporter) publishFirmware() {
	for component, version := range e.firmware.published {
		if e.firmware.versions[component] != version {
			e.firmware.info.DeleteLabelValues(component, formatFirmware(version))
			delete(e.firmware.published, component)
		}
	}
	for component, version := range e.firmware.versions {
		if e.firmware.published[component] != version {
			e.firmware.info.WithLabelValues(component, formatFirmware(version)).Set(1)
			e.firmware.published[component] = version
		}
	}
}

// refreshFirmware rereads the versions when the interval has passed, and on every poll while
// they are unconfirmed. A failed read keeps the last known versions and does not count as a
// failed poll. It reports whether the inverter was asked.
func (e *Exporter) refreshFirmware(ctx context.Context, source IdentitySource, logger *slog.Logger) bool {
	now := e.now()
	e.mu.Lock()
	previous := e.firmware.versions
	due := !e.firmware.confirmed || now.Sub(e.firmware.checkedAt) >= firmwareRefreshInterval
	if due {
		e.firmware.checkedAt = now
	}
	e.mu.Unlock()
	if !due {
		return false
	}

	registers, err := source.Identity(ctx)
	var current map[string]uint16
	if err == nil {
		current, err = e.catalog.FirmwareVersions(registers)
	}
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("inverter firmware read failed", "error", err)
		}
		return true
	}
	e.SetFirmware(current)
	if len(previous) > 0 {
		logFirmwareChanges(logger, previous, current)
	}
	return true
}

// logFirmwareChanges warns because Deye has changed register scales between releases
// without notice, and nothing else would point at the update as the cause.
func logFirmwareChanges(logger *slog.Logger, previous, current map[string]uint16) {
	components := maps.Clone(current)
	maps.Copy(components, previous)
	for component := range components {
		if previous[component] != current[component] {
			logger.Warn("inverter firmware changed; verify register scales with V*I against power",
				"component", component, "previous", formatFirmware(previous[component]), "current", formatFirmware(current[component]))
		}
	}
}
