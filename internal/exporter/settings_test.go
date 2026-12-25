package exporter

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

// settingsFixture polls a single-phase unit every five seconds.
type settingsFixture struct {
	t        *testing.T
	exporter *Exporter
	registry *prometheus.Registry
	clock    *fakeClock
	source   *inverterFake
	log      *bytes.Buffer
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	exporter, registry, clock, source := firmwareFixture(t)
	for address, value := range map[int]uint16{
		0x0036: 1, 0x00C8: 1, 0x00D5: 1, 0x00EB: 0, 0x00F4: 1, 0x00F7: 0, 0x00F8: 0x00FF, 0x011E: 0, 0x0146: 0x2600,
	} {
		source.snapshot[address] = value
	}
	return &settingsFixture{t: t, exporter: exporter, registry: registry, clock: clock, source: source, log: &bytes.Buffer{}}
}

func (f *settingsFixture) poll() {
	f.t.Helper()
	f.clock.current = f.clock.current.Add(5 * time.Second)
	_ = f.exporter.Poll(context.Background(), f.source, slog.New(slog.NewTextHandler(f.log, nil)))
	f.exporter.Publish()
}

// labels gathers a metric and returns value label by key label.
func (f *settingsFixture) labels(name, key, value string) map[string]string {
	f.t.Helper()
	families, err := f.registry.Gather()
	if err != nil {
		f.t.Fatal(err)
	}
	found := make(map[string]string)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.Metric {
			labels := make(map[string]string)
			for _, label := range metric.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if previous, exists := found[labels[key]]; exists {
				f.t.Errorf("%s %s has two series, %s and %s", name, labels[key], previous, labels[value])
			}
			found[labels[key]] = labels[value]
		}
	}
	return found
}

func (f *settingsFixture) settings() map[string]string {
	return f.labels("deye_inverter_setting_info", "setting", "value")
}

func TestSettingIsPublishedAfterTwoEqualSnapshots(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	if got := fixture.settings(); len(got) != 0 {
		t.Errorf("after one snapshot: %v, want nothing yet", got)
	}
	fixture.poll()
	want := map[string]string{
		"grid_type": "single_phase", "power_step": "1w", "battery_type": "lithium", "battery_control": "percentage",
		"generator_port": "generator", "work_mode": "zero_export_to_load", "solar_sell": "off", "time_of_use": "on", "external_meter": "off",
	}
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
	if strings.Contains(fixture.log.String(), "setting changed") {
		t.Errorf("the first values were logged as a change:\n%s", fixture.log)
	}

	fixture.source.snapshot[0x00EB] = 1
	fixture.poll()
	if got := fixture.settings()["generator_port"]; got != "generator" {
		t.Errorf("generator_port = %q after one snapshot, want the confirmed generator", got)
	}
	fixture.poll()
	want["generator_port"] = "smart_load"
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
	fixture.poll()
	log := fixture.log.String()
	if strings.Count(log, "setting changed") != 1 || !strings.Contains(log, "setting=generator_port previous=generator current=smart_load") {
		t.Errorf("want one log line with the setting and both values, got:\n%s", log)
	}
}

// An inverter that restarts can answer once with zeros.
func TestOneOddSnapshotIsNotASettingsChange(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	fixture.poll()
	want := fixture.settings()
	usual := fixture.source.snapshot
	odd := maps.Clone(usual)
	for _, setting := range deye.SinglePhase.Settings {
		odd[int(setting.Register)] = 0
	}
	for _, snapshot := range []map[int]uint16{odd, usual, odd, usual} {
		fixture.source.snapshot = snapshot
		fixture.poll()
		if got := fixture.settings(); !maps.Equal(got, want) {
			t.Fatalf("settings = %v, want %v", got, want)
		}
	}
	if strings.Contains(fixture.log.String(), "setting changed") {
		t.Errorf("a single odd snapshot was logged as a change:\n%s", fixture.log)
	}
}

func TestAMissingSettingKeepsItsLastValue(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	fixture.poll()
	want := fixture.settings()
	delete(fixture.source.snapshot, 0x011E)
	fixture.poll()
	fixture.poll()
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
}
