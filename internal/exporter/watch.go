package exporter

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	// settingsRefreshInterval spaces the rounds through the settings area. They share the logger
	// with the poll loop, and settings change rarely.
	settingsRefreshInterval = 5 * time.Minute
	// settingsReadAttempts is how many reads in a row may fail before a round is given up.
	settingsReadAttempts = 3
)

// watchState holds the raw registers of the settings area, to record changes of settings the
// exporter does not know by name.
type watchState struct {
	blocks    [][2]int
	registers []int
	raw       *prometheus.GaugeVec
	lastRead  prometheus.Gauge

	startedAt  time.Time      // of the present or last round
	pending    [][2]int       // blocks still to read in this round
	candidates map[int]uint16 // differed in the first pending block; the next read confirms them
	failures   int            // reads failed in a row
	postponed  bool           // gave way to a firmware read once

	completedAt time.Time // of the last round that read every block
	confirmed   map[int]uint16
	published   map[int]uint16
}

func newWatchState(registry *prometheus.Registry, profile deye.Profile) watchState {
	raw := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_inverter_setting_register",
		Help: "Raw value of each register in the inverter's settings area, to record changes of settings without a name.",
	}, []string{"register"})
	lastRead := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "deye_inverter_settings_last_read_timestamp_seconds",
		Help: "Unix timestamp of the last complete read of the inverter's settings area.",
	})
	registry.MustRegister(raw, lastRead)
	return watchState{
		blocks:    profile.SettingsBlocks(),
		registers: profile.WatchedRegisters(),
		raw:       raw,
		lastRead:  lastRead,
		confirmed: make(map[int]uint16),
		published: make(map[int]uint16),
	}
}

// refreshSettings reads the next block of the settings area: one per poll, so that it never adds
// more than one request, and a round every five minutes. A block in which something differed is
// read once more on the next poll, because an inverter that restarts can answer with garbage and
// a change counts only when a second read agrees. A register that keeps changing is not chased
// further. A failed read is tried again on the next poll, three times in a row at most.
//
// It runs after the poll is recorded, so a failure changes nothing else. When this poll already
// read the firmware it waits for the next one, so that two slow reads do not add up to a gap in
// the metrics. It waits only once in a row, because an inverter without a valid firmware version
// is asked for it on every poll.
func (e *Exporter) refreshSettings(ctx context.Context, source SettingsSource, firmwareRead bool, logger *slog.Logger) {
	block, due := e.nextSettingsBlock(firmwareRead)
	if !due {
		return
	}
	registers, err := source.Settings(ctx, block)

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.watch.failures++
		if e.watch.failures == settingsReadAttempts {
			e.watch.failures, e.watch.pending, e.watch.candidates = 0, nil, nil
			if ctx.Err() == nil {
				logger.Warn("inverter settings read failed", "error", err, "attempts", settingsReadAttempts, "next_round_in", settingsRefreshInterval.String())
			}
		}
		return
	}
	e.watch.failures = 0

	confirming := e.watch.candidates != nil
	differing := make(map[int]uint16)
	for _, address := range e.watch.registers {
		value, ok := registers[address]
		if !ok {
			continue
		}
		previous, known := e.watch.confirmed[address]
		if known && previous == value {
			continue
		}
		if candidate, seen := e.watch.candidates[address]; !seen || candidate != value {
			differing[address] = value
			continue
		}
		e.watch.confirmed[address] = value
		if known {
			logger.Info("inverter settings register changed", "register", formatRegister(address),
				"setting", e.catalog.SettingName(address), "previous", previous, "current", value)
		}
	}
	if !confirming && len(differing) > 0 {
		e.watch.candidates = differing
		return
	}
	e.watch.candidates = nil
	e.watch.pending = e.watch.pending[1:]
	if len(e.watch.pending) == 0 {
		e.watch.completedAt = e.now()
	}
}

// nextSettingsBlock starts a round when one is due and returns the block to read in this poll.
func (e *Exporter) nextSettingsBlock(firmwareRead bool) ([2]int, bool) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.watch.pending) == 0 && (e.watch.startedAt.IsZero() || now.Sub(e.watch.startedAt) >= settingsRefreshInterval) {
		e.watch.startedAt = now
		e.watch.pending = e.watch.blocks
	}
	if len(e.watch.pending) == 0 {
		return [2]int{}, false
	}
	if firmwareRead && !e.watch.postponed {
		e.watch.postponed = true
		return [2]int{}, false
	}
	e.watch.postponed = false
	return e.watch.pending[0], true
}

func formatRegister(address int) string { return fmt.Sprintf("0x%04X", address) }

// publishWatched brings the register series in line with the confirmed values, touching only what
// changed. The caller holds e.mu.
func (e *Exporter) publishWatched() {
	for address, value := range e.watch.confirmed {
		if previous, exists := e.watch.published[address]; exists && previous == value {
			continue
		}
		e.watch.raw.WithLabelValues(formatRegister(address)).Set(float64(value))
		e.watch.published[address] = value
	}
	if !e.watch.completedAt.IsZero() {
		e.watch.lastRead.Set(float64(e.watch.completedAt.Unix()))
	}
}
