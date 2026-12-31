package exporter

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

type SnapshotSource interface {
	Snapshot(context.Context) (map[int]uint16, error)
}

// IdentitySource rereads the registers that describe the inverter itself.
type IdentitySource interface {
	Identity(context.Context) (map[int]uint16, error)
}

// SettingsSource reads one block of the area where the inverter keeps its settings.
type SettingsSource interface {
	Settings(ctx context.Context, block [2]int) (map[int]uint16, error)
}

// InverterSource is everything the poll loop reads.
type InverterSource interface {
	SnapshotSource
	IdentitySource
	SettingsSource
}

type Config struct {
	Profile            deye.Profile
	BatteryCapacityKWh float64
	PollInterval       time.Duration
	ValidationDelay    time.Duration
	MetricExpiration   time.Duration
}

type series struct {
	values     []float64
	lastUpdate time.Time
}

type Exporter struct {
	mu sync.Mutex

	now              func() time.Time
	catalog          deye.Profile // as configured
	profile          deye.Profile // catalog with the scales of the running firmware
	capacity         int
	bufferExpiration time.Duration
	metricExpiration time.Duration
	definitions      map[string]deye.Metric
	series           map[string]*series
	lastUpdate       map[string]time.Time
	gauges           map[string]*prometheus.GaugeVec
	lastSuccess      time.Time
	firmware         firmwareState
	settings         settingsState
	watch            watchState
	spareInputs      map[string]bool // solar inputs not published until they produce power

	up                   prometheus.Gauge
	pollsTotal           *prometheus.CounterVec
	pollDuration         prometheus.Histogram
	lastSuccessTimestamp prometheus.Gauge
}

func New(registry *prometheus.Registry, cfg Config) *Exporter {
	return newWithClock(registry, cfg, time.Now)
}

func newWithClock(registry *prometheus.Registry, cfg Config, now func() time.Time) *Exporter {
	capacity := max(1, int(math.Ceil(float64(cfg.ValidationDelay)/float64(cfg.PollInterval))))
	exporter := &Exporter{
		now:              now,
		catalog:          cfg.Profile,
		profile:          cfg.Profile,
		capacity:         capacity,
		bufferExpiration: 2 * cfg.ValidationDelay,
		metricExpiration: cfg.MetricExpiration,
		definitions:      make(map[string]deye.Metric, len(cfg.Profile.Metrics)),
		series:           make(map[string]*series, len(cfg.Profile.Metrics)),
		lastUpdate:       make(map[string]time.Time, len(cfg.Profile.Metrics)),
		spareInputs:      make(map[string]bool, len(cfg.Profile.SparePVStrings)),
		gauges:           make(map[string]*prometheus.GaugeVec, len(cfg.Profile.Metrics)),
		up: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "deye_up",
			Help: "Whether the most recent complete inverter poll succeeded.",
		}),
		pollsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "deye_exporter_polls_total",
			Help: "Total number of complete inverter poll attempts by result.",
		}, []string{"result"}),
		pollDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "deye_exporter_poll_duration_seconds",
			Help:    "Time spent reading a complete inverter snapshot.",
			Buckets: prometheus.DefBuckets,
		}),
		lastSuccessTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "deye_exporter_last_success_timestamp_seconds",
			Help: "Unix timestamp of the last successful complete inverter poll.",
		}),
	}

	for _, input := range cfg.Profile.SparePVStrings {
		exporter.spareInputs[input] = true
	}
	registry.MustRegister(exporter.up, exporter.pollsTotal, exporter.pollDuration, exporter.lastSuccessTimestamp)
	exporter.up.Set(0)
	exporter.pollsTotal.WithLabelValues("success").Add(0)
	exporter.pollsTotal.WithLabelValues("error").Add(0)
	exporter.lastSuccessTimestamp.Set(0)
	exporter.firmware = newFirmwareState(registry)
	exporter.settings = newSettingsState(registry)
	exporter.watch = newWatchState(registry, cfg.Profile)
	if cfg.BatteryCapacityKWh > 0 {
		batteryCapacity := prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "deye_battery_capacity_kwh",
			Help: "Configured usable battery capacity used for charge and runtime estimates. [kWh]",
		})
		registry.MustRegister(batteryCapacity)
		batteryCapacity.Set(cfg.BatteryCapacityKWh)
	}

	// Several metrics can share a name and differ only by label (phase, PV string), so
	// gauges are created per name while all other state is keyed per series.
	for _, definition := range cfg.Profile.Metrics {
		exporter.definitions[definition.SeriesKey()] = definition
		if _, exists := exporter.gauges[definition.Name]; exists {
			continue
		}
		help := definition.Help
		if definition.Unit != "" {
			help = fmt.Sprintf("%s [%s]", help, definition.Unit)
		}
		gauge := prometheus.NewGaugeVec(
			prometheus.GaugeOpts{Name: definition.Name, Help: help},
			definition.LabelKeys(),
		)
		registry.MustRegister(gauge)
		exporter.gauges[definition.Name] = gauge
	}
	return exporter
}

// SetIdentity publishes what the inverter reports about itself as a constant-1 info
// metric. Fields the hardware does not supply are omitted rather than published as zero,
// so a missing label means "unknown" instead of "zero watts".
func (e *Exporter) SetIdentity(registry *prometheus.Registry, profile deye.Profile, identity deye.Identity) error {
	labels := map[string]string{
		"profile":      profile.Name,
		"device_type":  fmt.Sprintf("0x%04X", identity.DeviceType),
		"device_class": identity.DeviceClass,
	}
	if identity.RatedPowerW > 0 {
		labels["rated_power_watts"] = strconv.FormatFloat(identity.RatedPowerW, 'f', -1, 64)
	}
	if identity.Phases > 0 {
		labels["phases"] = strconv.Itoa(identity.Phases)
	}
	if identity.MPPTs > 0 {
		labels["mppts"] = strconv.Itoa(identity.MPPTs)
	}
	if identity.ControlBoard != "" {
		labels["firmware_control"] = identity.ControlBoard
	}
	if identity.CommBoard != "" {
		labels["firmware_comm"] = identity.CommBoard
	}

	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_inverter_info",
		Help: "Inverter identity as reported by the device; always 1.",
	}, keys)
	if err := registry.Register(info); err != nil {
		return fmt.Errorf("register deye_inverter_info: %w", err)
	}
	info.With(labels).Set(1)
	return nil
}

// Poll reads one snapshot and records it. The firmware is checked between the two, because it
// decides the scale of some registers and an update is most likely right after an outage.
func (e *Exporter) Poll(ctx context.Context, source InverterSource, logger *slog.Logger) error {
	started := e.now()
	registers, err := source.Snapshot(ctx)
	elapsed := e.now().Sub(started)
	if err == nil {
		firmwareRead := e.refreshFirmware(ctx, source, logger)
		var values map[string]float64
		values, err = e.decode(registers)
		if err == nil {
			e.dropSpareInputs(values, logger)
			e.recordSuccess(values, e.now())
			e.logOmissions(registers, logger)
			e.recordSettings(registers, logger)
			e.refreshSettings(ctx, source, firmwareRead, logger)
		}
	}
	e.pollDuration.Observe(elapsed.Seconds())
	if err != nil {
		e.recordFailure()
		return err
	}
	return nil
}

func (e *Exporter) recordSuccess(values map[string]float64, now time.Time) {
	e.mu.Lock()
	for key, value := range values {
		state := e.series[key]
		if state == nil {
			state = &series{values: make([]float64, 0, e.capacity)}
			e.series[key] = state
		}
		state.values = append(state.values, value)
		if len(state.values) > e.capacity {
			state.values = state.values[len(state.values)-e.capacity:]
		}
		state.lastUpdate = now
		e.lastUpdate[key] = now
	}
	e.lastSuccess = now
	e.mu.Unlock()

	e.up.Set(1)
	e.pollsTotal.WithLabelValues("success").Inc()
	e.lastSuccessTimestamp.Set(float64(now.Unix()))
}

// recordFailure also forgets settings that were seen once. An inverter that restarts can answer
// with the same garbage before and after an outage, and that must not count as two readings.
func (e *Exporter) recordFailure() {
	e.mu.Lock()
	e.firmware.confirmed = false
	clear(e.settings.pending)
	e.watch.candidates = nil
	e.mu.Unlock()
	e.up.Set(0)
	e.pollsTotal.WithLabelValues("error").Inc()
}

func (e *Exporter) Publish() {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, state := range e.series {
		definition := e.definitions[key]
		gauge := e.gauges[definition.Name]
		if now.Sub(state.lastUpdate) >= e.bufferExpiration {
			gauge.DeleteLabelValues(definition.LabelValues()...)
			delete(e.series, key)
			continue
		}
		if len(state.values) < e.capacity {
			continue
		}
		value := state.values[len(state.values)-1]
		if definition.Aggregation == deye.Average {
			var sum float64
			for _, sample := range state.values {
				sum += sample
			}
			value = sum / float64(len(state.values))
		}
		gauge.WithLabelValues(definition.LabelValues()...).Set(value)
	}
	e.publishFirmware()
	e.publishSettings()
	e.publishWatched()
}

func (e *Exporter) Cleanup() {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, lastUpdate := range e.lastUpdate {
		if now.Sub(lastUpdate) < e.metricExpiration {
			continue
		}
		definition := e.definitions[key]
		e.gauges[definition.Name].DeleteLabelValues(definition.LabelValues()...)
		delete(e.series, key)
		delete(e.lastUpdate, key)
	}
	if e.lastSuccess.IsZero() || now.Sub(e.lastSuccess) >= e.metricExpiration {
		e.up.Set(0)
	}
}

// Ready reports whether the exporter still holds fresh data. It deliberately tracks
// staleness rather than the outcome of the most recent poll: a single failure with
// seconds-old data is not a reason to be pulled out of service, and PollAttempts
// already retries a snapshot before it is reported as failed. Use deye_up for the
// instantaneous poll result.
func (e *Exporter) Ready() bool {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.lastSuccess.IsZero() && now.Sub(e.lastSuccess) < e.metricExpiration
}

func (e *Exporter) RunPoller(ctx context.Context, source InverterSource, interval time.Duration, logger *slog.Logger) {
	e.pollAndLog(ctx, source, logger)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.pollAndLog(ctx, source, logger)
		}
	}
}

func (e *Exporter) pollAndLog(ctx context.Context, source InverterSource, logger *slog.Logger) {
	if err := e.Poll(ctx, source, logger); err != nil && ctx.Err() == nil {
		logger.Warn("inverter poll failed", "error", err)
	}
}

func (e *Exporter) RunCleanup(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.Cleanup()
		}
	}
}
