package exporter

import (
	"context"
	"log/slog"
	"maps"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// firmwareRefreshInterval spaces the identity reads that watch for a firmware update. An
// update is a rare event, and each read shares the logger with the poll loop.
const firmwareRefreshInterval = 5 * time.Minute

// firmwareState holds the last known version of each component. It has no expiration: the
// versions of an inverter that stops answering are still the last ones it reported.
type firmwareState struct {
	info      *prometheus.GaugeVec
	versions  map[string]string
	published map[string]string
	checkedAt time.Time
}

func newFirmwareState(registry *prometheus.Registry) firmwareState {
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_inverter_firmware_info",
		Help: "Firmware version of each inverter component as the raw register in hex; always 1.",
	}, []string{"component", "version"})
	registry.MustRegister(info)
	return firmwareState{info: info, published: make(map[string]string)}
}

// SetFirmware records the versions read from the inverter. The next scrape publishes them.
func (e *Exporter) SetFirmware(versions map[string]string) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.firmware.versions = maps.Clone(versions)
	e.firmware.checkedAt = now
}

// publishFirmware brings the info series in line with the recorded versions, touching only
// what changed. The caller holds e.mu.
func (e *Exporter) publishFirmware() {
	for component, version := range e.firmware.published {
		if e.firmware.versions[component] != version {
			e.firmware.info.DeleteLabelValues(component, version)
			delete(e.firmware.published, component)
		}
	}
	for component, version := range e.firmware.versions {
		if e.firmware.published[component] != version {
			e.firmware.info.WithLabelValues(component, version).Set(1)
			e.firmware.published[component] = version
		}
	}
}

// refreshFirmware rereads the versions when the interval has passed. A failed read costs
// nothing but the wait for the next one: it keeps the last known versions and does not
// count as a failed poll.
func (e *Exporter) refreshFirmware(ctx context.Context, source IdentitySource, logger *slog.Logger) {
	now := e.now()
	e.mu.Lock()
	previous := e.firmware.versions
	due := now.Sub(e.firmware.checkedAt) >= firmwareRefreshInterval
	if due {
		e.firmware.checkedAt = now
	}
	e.mu.Unlock()
	if !due {
		return
	}

	registers, err := source.Identity(ctx)
	var current map[string]string
	if err == nil {
		current, err = e.profile.FirmwareVersions(registers)
	}
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("inverter firmware read failed", "error", err)
		}
		return
	}
	e.SetFirmware(current)
	if len(previous) > 0 {
		logFirmwareChanges(logger, previous, current)
	}
}

// logFirmwareChanges warns because Deye has changed register scales between releases
// without notice, and nothing else would point at the update as the cause.
func logFirmwareChanges(logger *slog.Logger, previous, current map[string]string) {
	components := maps.Clone(current)
	maps.Copy(components, previous)
	for component := range components {
		if previous[component] != current[component] {
			logger.Warn("inverter firmware changed; verify register scales with V*I against power",
				"component", component, "previous", previous[component], "current", current[component])
		}
	}
}
