package exporter

import (
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
)

// settingsState holds the inverter's named settings. Like the firmware versions they have no
// expiration: the last ones an inverter reported are still its settings while it is silent.
type settingsState struct {
	info      *prometheus.GaugeVec
	pending   map[string]string // seen once, waiting for a second snapshot
	confirmed map[string]string
	published map[string]string
	omissions map[string]bool // reasons why metrics are left out at present
}

func newSettingsState(registry *prometheus.Registry) settingsState {
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_inverter_setting_info",
		Help: "Inverter settings by name; always 1. A value without a name is shown as its number.",
	}, []string{"setting", "value"})
	registry.MustRegister(info)
	return settingsState{
		info:      info,
		pending:   make(map[string]string),
		confirmed: make(map[string]string),
		published: make(map[string]string),
		omissions: make(map[string]bool),
	}
}

// logOmissions reports when a rule starts or stops leaving metrics out. Without it a metric that
// disappeared would look like a fault.
func (e *Exporter) logOmissions(registers map[int]uint16, logger *slog.Logger) {
	e.mu.Lock()
	defer e.mu.Unlock()
	active := make(map[string]bool)
	for _, reason := range e.catalog.ActiveOmissions(registers) {
		active[reason] = true
		if !e.settings.omissions[reason] {
			logger.Info("leaving out metrics that do not apply", "reason", reason)
		}
	}
	for reason := range e.settings.omissions {
		if !active[reason] {
			logger.Info("publishing metrics again", "no_longer", reason)
		}
	}
	e.settings.omissions = active
}

// recordSettings takes the named settings from a snapshot. A new value counts once two snapshots
// in a row agree on it, because an inverter that restarts can answer with zeros or garbage.
func (e *Exporter) recordSettings(registers map[int]uint16, logger *slog.Logger) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for setting, value := range e.catalog.SettingValues(registers) {
		previous, known := e.settings.confirmed[setting]
		if known && previous == value {
			delete(e.settings.pending, setting)
			continue
		}
		if e.settings.pending[setting] != value {
			e.settings.pending[setting] = value
			continue
		}
		delete(e.settings.pending, setting)
		e.settings.confirmed[setting] = value
		if known {
			logger.Info("inverter setting changed", "setting", setting, "previous", previous, "current", value)
		}
	}
}

// publishSettings brings the info series in line with the confirmed settings. The caller holds
// e.mu.
func (e *Exporter) publishSettings() {
	for setting, value := range e.settings.confirmed {
		previous, exists := e.settings.published[setting]
		if exists && previous == value {
			continue
		}
		if exists {
			e.settings.info.DeleteLabelValues(setting, previous)
		}
		e.settings.info.WithLabelValues(setting, value).Set(1)
		e.settings.published[setting] = value
	}
}
