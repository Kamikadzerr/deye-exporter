package exporter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type fakeClock struct{ current time.Time }

func (c *fakeClock) Now() time.Time { return c.current }

type queuedSource struct {
	mu        sync.Mutex
	registers []map[int]uint16
	err       error
	next      int
}

func (s *queuedSource) Snapshot(context.Context) (map[int]uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	value := s.registers[min(s.next, len(s.registers)-1)]
	s.next++
	return value, nil
}

func (s *queuedSource) Settings(context.Context, [2]int) (map[int]uint16, error) { return nil, nil }

func (s *queuedSource) Identity(context.Context) (map[int]uint16, error) {
	return nil, errors.New("queuedSource has no identity")
}

func completeRegisters(pvPower, dailyProduction uint16) map[int]uint16 {
	registers := completeProfileRegisters(deye.SinglePhase)
	registers[0x00BA] = pvPower // deye_pv_power{string="1"}
	registers[0x00B8] = pvPower // deye_battery_soc, unlabelled
	registers[0x006C] = dailyProduction
	return registers
}

func completeProfileRegisters(profile deye.Profile) map[int]uint16 {
	registers := make(map[int]uint16)
	for _, metric := range profile.Metrics {
		for _, address := range metric.Registers {
			registers[int(address)] = 0
		}
	}
	return registers
}

func TestBatteryLimitMetricsPublish(t *testing.T) {
	tests := []struct {
		name      string
		profile   deye.Profile
		registers map[int]uint16
		want      map[string]float64
	}{
		{
			name:    "single-phase",
			profile: deye.SinglePhase,
			registers: map[int]uint16{
				0x00CC: 400, 0x00D2: 76, 0x00D3: 185,
				0x00D9: 4, 0x00DA: 10, 0x00DB: 10,
				0x0138: 5610, 0x0139: 0, 0x013A: 133, 0x013B: 190,
			},
			want: map[string]float64{
				"deye_battery_capacity_ah":            400,
				"deye_battery_configured_capacity_ah": 400,
				"deye_battery_max_charge_current":     76,
				"deye_battery_max_discharge_current":  185,
				"deye_battery_shutdown_soc":           4,
				"deye_battery_restart_soc":            10,
				"deye_battery_low_soc":                10,
				"deye_bms_charge_voltage_limit":       56.1,
				"deye_bms_discharge_voltage_limit":    0,
				"deye_bms_allowed_charge_current":     133,
				"deye_bms_allowed_discharge_current":  190,
			},
		},
		{
			name:    "three-phase-hv",
			profile: deye.ThreePhaseHV,
			registers: map[int]uint16{
				0x0250: 200, 0x0066: 400, 0x006C: 40, 0x006D: 40,
				0x0073: 5, 0x0074: 15, 0x0075: 12,
				0x00D2: 6912, 0x00D3: 0, 0x00D4: 100, 0x00D5: 100,
			},
			want: map[string]float64{
				"deye_battery_capacity_ah":            200,
				"deye_battery_configured_capacity_ah": 400,
				"deye_battery_max_charge_current":     40,
				"deye_battery_max_discharge_current":  40,
				"deye_battery_shutdown_soc":           5,
				"deye_battery_restart_soc":            15,
				"deye_battery_low_soc":                12,
				"deye_bms_charge_voltage_limit":       691.2,
				"deye_bms_discharge_voltage_limit":    0,
				"deye_bms_allowed_charge_current":     100,
				"deye_bms_allowed_discharge_current":  100,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			registry := prometheus.NewRegistry()
			exporter := New(registry, Config{
				Profile: test.profile, PollInterval: 5 * time.Second,
				ValidationDelay: 5 * time.Second, MetricExpiration: 45 * time.Second,
			})
			registers := completeProfileRegisters(test.profile)
			for address, value := range test.registers {
				registers[address] = value
			}
			if err := exporter.Poll(context.Background(), &queuedSource{registers: []map[int]uint16{registers}}, quietLogger()); err != nil {
				t.Fatalf("Poll() error = %v", err)
			}
			exporter.Publish()
			for name, want := range test.want {
				got, ok := gatheredValue(t, registry, name)
				if !ok || math.Abs(got-want) > 0.001 {
					t.Errorf("%s = %v, %v; want %v, true", name, got, ok, want)
				}
			}
		})
	}
}

func TestBufferPublishAndExpiration(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &queuedSource{registers: []map[int]uint16{
		completeRegisters(10, 10),
		completeRegisters(20, 20),
		completeRegisters(30, 30),
	}}

	for index := 0; index < 2; index++ {
		if err := exporter.Poll(context.Background(), source, quietLogger()); err != nil {
			t.Fatalf("Poll() error = %v", err)
		}
		exporter.Publish()
		if _, ok := gatheredValue(t, registry, "deye_battery_soc"); ok {
			t.Fatal("metric published before buffer reached capacity")
		}
		clock.current = clock.current.Add(5 * time.Second)
	}
	if err := exporter.Poll(context.Background(), source, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	exporter.Publish()
	if got, ok := gatheredValue(t, registry, "deye_battery_soc"); !ok || got != 20 {
		t.Fatalf("deye_battery_soc = %v, %v; want 20, true", got, ok)
	}
	if got, ok := gatheredValue(t, registry, "deye_daily_production"); !ok || got != 3 {
		t.Fatalf("deye_daily_production = %v, %v; want latest scaled value 3, true", got, ok)
	}

	clock.current = clock.current.Add(30 * time.Second)
	exporter.Publish()
	if _, ok := gatheredValue(t, registry, "deye_battery_soc"); ok {
		t.Fatal("metric remains after short buffer expiration")
	}
	if _, ok := exporter.series["deye_battery_soc"]; ok {
		t.Fatal("sample buffer remains after short buffer expiration")
	}
	if _, ok := exporter.lastUpdate["deye_battery_soc"]; !ok {
		t.Fatal("last-update timestamp removed before full expiration")
	}

	clock.current = clock.current.Add(16 * time.Second)
	exporter.Cleanup()
	if _, ok := exporter.series["deye_battery_soc"]; ok {
		t.Fatal("series state remains after full expiration")
	}
	if _, ok := exporter.lastUpdate["deye_battery_soc"]; ok {
		t.Fatal("last-update timestamp remains after full expiration")
	}
	if exporter.Ready() {
		t.Fatal("Ready() = true after expiration")
	}
}

// After the buffer expires, a metric does not come back on the first successful poll:
// the buffer has to refill before Publish will emit anything. That blind window is
// roughly ValidationDelay long and is easy to mistake for a stuck exporter.
func TestMetricRepublishesOnlyAfterBufferRefills(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &queuedSource{registers: []map[int]uint16{completeRegisters(10, 10)}}

	for index := 0; index < 3; index++ {
		if err := exporter.Poll(context.Background(), source, quietLogger()); err != nil {
			t.Fatalf("Poll() error = %v", err)
		}
		clock.current = clock.current.Add(5 * time.Second)
	}
	exporter.Publish()
	if _, ok := gatheredValue(t, registry, "deye_battery_soc"); !ok {
		t.Fatal("metric not published once the buffer was full")
	}

	clock.current = clock.current.Add(30 * time.Second)
	exporter.Publish()
	if _, ok := gatheredValue(t, registry, "deye_battery_soc"); ok {
		t.Fatal("metric survived buffer expiration")
	}

	for index := 0; index < 2; index++ {
		if err := exporter.Poll(context.Background(), source, quietLogger()); err != nil {
			t.Fatalf("Poll() error = %v", err)
		}
		exporter.Publish()
		if _, ok := gatheredValue(t, registry, "deye_battery_soc"); ok {
			t.Fatalf("metric republished after %d of 3 polls", index+1)
		}
		clock.current = clock.current.Add(5 * time.Second)
	}
	if err := exporter.Poll(context.Background(), source, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	exporter.Publish()
	if _, ok := gatheredValue(t, registry, "deye_battery_soc"); !ok {
		t.Fatal("metric did not republish once the buffer refilled")
	}
}

// TestConcurrentPollPublishCleanup deliberately asserts nothing. It exists to drive the
// three mutating entry points at once under -race; the detector is the assertion.
func TestConcurrentPollPublishCleanup(t *testing.T) {
	registry := prometheus.NewRegistry()
	exporter := New(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Millisecond, ValidationDelay: 15 * time.Millisecond, MetricExpiration: 45 * time.Millisecond,
	})
	source := &queuedSource{registers: []map[int]uint16{completeRegisters(10, 10)}}

	var wait sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for iteration := 0; iteration < 20; iteration++ {
				_ = exporter.Poll(context.Background(), source, quietLogger())
				exporter.Publish()
				exporter.Cleanup()
			}
		}()
	}
	wait.Wait()
}

func TestRunPollerStopsWithContext(t *testing.T) {
	registry := prometheus.NewRegistry()
	exporter := New(registry, Config{Profile: deye.SinglePhase,
		PollInterval: time.Millisecond, ValidationDelay: time.Millisecond, MetricExpiration: 3 * time.Millisecond,
	})
	source := &queuedSource{registers: []map[int]uint16{completeRegisters(1, 1)}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		exporter.RunPoller(ctx, source, time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunPoller did not stop after context cancellation")
	}
}

func TestPollFailureMarksNotReady(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)
	source := &queuedSource{err: errors.New("offline")}
	if err := exporter.Poll(context.Background(), source, quietLogger()); err == nil {
		t.Fatal("Poll() error = nil")
	}
	if exporter.Ready() {
		t.Fatal("Ready() = true after failed poll")
	}
	if got, ok := gatheredValue(t, registry, "deye_up"); !ok || got != 0 {
		t.Fatalf("deye_up = %v, %v; want 0, true", got, ok)
	}
}

// A snapshot can arrive complete and still be undecodable. That must fail the whole poll
// rather than publish a partial set.
func TestPollFailsWhenSnapshotIsMissingARegister(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)

	incomplete := completeRegisters(10, 10)
	delete(incomplete, 0x00BA)
	source := &queuedSource{registers: []map[int]uint16{incomplete}}

	err := exporter.Poll(context.Background(), source, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "missing register 0x00BA") {
		t.Fatalf("Poll() error = %v, want missing register error", err)
	}
	if exporter.Ready() {
		t.Fatal("Ready() = true after a decode failure")
	}
	if got, ok := gatheredValue(t, registry, "deye_up"); !ok || got != 0 {
		t.Fatalf("deye_up = %v, %v; want 0, true", got, ok)
	}
}

// Readiness tracks data staleness, not the last packet: one failed poll on top of fresh
// data must not pull the exporter out of service, but expired data must.
func TestReadyToleratesTransientFailureUntilDataExpires(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)

	if err := exporter.Poll(context.Background(), &queuedSource{registers: []map[int]uint16{completeRegisters(1, 1)}}, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	clock.current = clock.current.Add(5 * time.Second)
	if err := exporter.Poll(context.Background(), &queuedSource{err: errors.New("offline")}, quietLogger()); err == nil {
		t.Fatal("Poll() error = nil, want failure")
	}
	if !exporter.Ready() {
		t.Fatal("Ready() = false after a single transient failure with five-second-old data")
	}
	if got, ok := gatheredValue(t, registry, "deye_up"); !ok || got != 0 {
		t.Fatalf("deye_up = %v, %v; want 0 immediately after a failed poll", got, ok)
	}

	clock.current = clock.current.Add(45 * time.Second)
	if exporter.Ready() {
		t.Fatal("Ready() = true after data passed metric expiration")
	}
}

func TestPollsTotalCountsBothResults(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)

	if err := exporter.Poll(context.Background(), &queuedSource{registers: []map[int]uint16{completeRegisters(1, 1)}}, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if err := exporter.Poll(context.Background(), &queuedSource{err: errors.New("offline")}, quietLogger()); err == nil {
		t.Fatal("Poll() error = nil, want failure")
	}
	if got := labeledCounter(t, registry, "deye_exporter_polls_total", "success"); got != 1 {
		t.Fatalf("polls_total{result=success} = %v, want 1", got)
	}
	if got := labeledCounter(t, registry, "deye_exporter_polls_total", "error"); got != 1 {
		t.Fatalf("polls_total{result=error} = %v, want 1", got)
	}
}

func TestHealthAndReadinessHandlers(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)
	handler := exporter.Handler(registry)

	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/-/healthy", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status = %d", health.Code)
	}
	ready := httptest.NewRecorder()
	handler.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/-/ready", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("initial readiness status = %d", ready.Code)
	}

	if err := exporter.Poll(context.Background(), &queuedSource{registers: []map[int]uint16{completeRegisters(1, 1)}}, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	ready = httptest.NewRecorder()
	handler.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/-/ready", nil))
	if ready.Code != http.StatusOK {
		t.Fatalf("readiness status after successful poll = %d", ready.Code)
	}
}

// Series that share a metric name must publish independently, each keeping its own
// buffer and its own label tuple. This is what lets one dashboard panel render two
// phases on one inverter and three on another.
func TestLabelledSeriesPublishIndependently(t *testing.T) {
	registry := prometheus.NewRegistry()
	clock := &fakeClock{current: time.Unix(1_700_000_000, 0)}
	exporter := newWithClock(registry, Config{Profile: deye.SinglePhase,
		PollInterval: 5 * time.Second, ValidationDelay: 5 * time.Second, MetricExpiration: 45 * time.Second}, clock.Now)

	registers := completeRegisters(0, 0)
	registers[0x00BA] = 1200 // PV string 1
	registers[0x00BB] = 800  // PV string 2
	registers[0x0096] = 2301 // grid L1, x0.1
	registers[0x0097] = 2280 // grid L2, x0.1
	if err := exporter.Poll(context.Background(), &queuedSource{registers: []map[int]uint16{registers}}, quietLogger()); err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	exporter.Publish()

	for _, test := range []struct {
		name  string
		label string
		want  float64
	}{
		{"deye_pv_power", "1", 1200},
		{"deye_pv_power", "2", 800},
		{"deye_grid_voltage", "l1", 230.1},
		{"deye_grid_voltage", "l2", 228},
	} {
		got, ok := labelledValue(t, registry, test.name, test.label)
		if !ok {
			t.Errorf("%s with label %q not published", test.name, test.label)
			continue
		}
		if math.Abs(got-test.want) > 0.001 {
			t.Errorf("%s{%s} = %v, want %v", test.name, test.label, got, test.want)
		}
	}
}

func labelledValue(t *testing.T, registry *prometheus.Registry, name, labelValue string) (float64, bool) {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.Metric {
			for _, pair := range metric.Label {
				if pair.GetValue() == labelValue {
					return metricValue(metric), true
				}
			}
		}
	}
	return 0, false
}

func TestConfiguredBatteryCapacityMetric(t *testing.T) {
	registry := prometheus.NewRegistry()
	New(registry, Config{
		Profile:            deye.SinglePhase,
		BatteryCapacityKWh: 40.96,
		PollInterval:       5 * time.Second,
		ValidationDelay:    15 * time.Second,
		MetricExpiration:   45 * time.Second,
	})

	if got, ok := gatheredValue(t, registry, "deye_battery_capacity_kwh"); !ok || got != 40.96 {
		t.Fatalf("deye_battery_capacity_kwh = %v, %v; want 40.96, true", got, ok)
	}
}

func TestBatteryCapacityMetricOmittedWhenUnknown(t *testing.T) {
	registry := prometheus.NewRegistry()
	New(registry, Config{
		Profile:          deye.SinglePhase,
		PollInterval:     5 * time.Second,
		ValidationDelay:  15 * time.Second,
		MetricExpiration: 45 * time.Second,
	})

	if _, ok := gatheredValue(t, registry, "deye_battery_capacity_kwh"); ok {
		t.Fatal("deye_battery_capacity_kwh published without a configured capacity")
	}
}

func gatheredValue(t *testing.T, registry *prometheus.Registry, name string) (float64, bool) {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, family := range families {
		if family.GetName() != name || len(family.Metric) == 0 {
			continue
		}
		return metricValue(family.Metric[0]), true
	}
	return 0, false
}

func labeledCounter(t *testing.T, registry *prometheus.Registry, name, labelValue string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.Metric {
			for _, pair := range metric.Label {
				if pair.GetValue() == labelValue {
					return metricValue(metric)
				}
			}
		}
	}
	t.Fatalf("%s with label value %q not found", name, labelValue)
	return 0
}

func metricValue(metric *dto.Metric) float64 {
	switch {
	case metric.Gauge != nil:
		return metric.Gauge.GetValue()
	case metric.Counter != nil:
		return metric.Counter.GetValue()
	default:
		return 0
	}
}
