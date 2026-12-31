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
	// settingsReadAttempts is how many reads of a block in a row may fail before the round goes on
	// without it.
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
	failures   int            // reads of the first pending block that failed in a row
	postponed  bool           // gave way to a firmware read once
	incomplete bool           // this round skipped a block the inverter has answered before

	answered map[[2]int]bool // blocks the inverter has answered at least once
	silent   map[[2]int]bool // blocks skipped in the last round that reached them

	completedAt time.Time // of the last round that read every block the inverter has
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
		answered:  make(map[[2]int]bool),
		silent:    make(map[[2]int]bool),
		confirmed: make(map[int]uint16),
		published: make(map[int]uint16),
	}
}

// refreshSettings reads the next block of the settings area: one per poll, so that it never adds
// more than one request, and a round every five minutes. A block in which something differed is
// read once more on the next poll, because an inverter that restarts can answer with garbage and
// a change counts only when a second read agrees. A register that keeps changing is not chased
// further.
//
// A failed read is tried again on the next poll, three times in a row at most. Then the round goes
// on without the block, because models differ in how far their settings reach. A block skipped
// that way gets one try in each following round, and is reported only once.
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
		if ctx.Err() != nil {
			return
		}
		e.watch.failures++
		if e.watch.failures < settingsReadAttempts && !e.watch.silent[block] {
			return
		}
		if !e.watch.silent[block] {
			e.watch.silent[block] = true
			logger.Warn("inverter does not answer a block of its settings; it is tried again in every round", "error", err,
				"registers", formatRegister(block[0])+"-"+formatRegister(block[1]), "round_every", settingsRefreshInterval.String())
		}
		e.watch.incomplete = e.watch.incomplete || e.watch.answered[block]
		e.finishBlock()
		return
	}
	e.watch.failures = 0
	e.watch.answered[block] = true
	delete(e.watch.silent, block)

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
	e.finishBlock()
}

// finishBlock goes on to the next block of the round. The caller holds e.mu.
func (e *Exporter) finishBlock() {
	e.watch.failures, e.watch.candidates = 0, nil
	e.watch.pending = e.watch.pending[1:]
	if len(e.watch.pending) == 0 && !e.watch.incomplete && len(e.watch.answered) > 0 {
		e.watch.completedAt = e.now()
	}
}

// nextSettingsBlock starts a round when one is due and returns the block to read in this poll.
func (e *Exporter) nextSettingsBlock(firmwareRead bool) ([2]int, bool) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.watch.pending) == 0 && (e.watch.startedAt.IsZero() || now.Sub(e.watch.startedAt) >= settingsRefreshInterval) {
		e.watch.startedAt, e.watch.incomplete = now, false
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
