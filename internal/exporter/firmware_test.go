package exporter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

// inverterFake answers polls and identity reads the way one inverter would.
type inverterFake struct {
	snapshot      map[int]uint16
	snapshotErr   error
	identity      map[int]uint16
	identityErr   error
	identityReads int
	settings      map[int]uint16
	settingsErr   error
	settingsReads int
	// oddRead replaces registers once, in the next read of the block that holds them.
	oddRead map[int]uint16
	// failReads makes that many settings reads fail.
	failReads int
	// missingBlock is the start of a settings block this inverter does not answer.
	missingBlock int
	missingReads int
}

func (f *inverterFake) Snapshot(context.Context) (map[int]uint16, error) {
	return f.snapshot, f.snapshotErr
}

func (f *inverterFake) Identity(context.Context) (map[int]uint16, error) {
	f.identityReads++
	return f.identity, f.identityErr
}

func (f *inverterFake) Settings(_ context.Context, block [2]int) (map[int]uint16, error) {
	f.settingsReads++
	if f.failReads > 0 {
		f.failReads--
		return nil, errors.New("timeout")
	}
	if block[0] == f.missingBlock {
		f.missingReads++
		return nil, errors.New("illegal data address")
	}
	if f.settingsErr != nil {
		return nil, f.settingsErr
	}
	registers := make(map[int]uint16)
	for address := block[0]; address <= block[1]; address++ {
		if value, ok := f.settings[address]; ok {
			registers[address] = value
		}
		if value, ok := f.oddRead[address]; ok {
			registers[address] = value
			delete(f.oddRead, address)
		}
	}
	return registers, nil
}

func firmwareFixture(t *testing.T) (*Exporter, *prometheus.Registry, *fakeClock, *inverterFake) {
	t.Helper()
	clock := &fakeClock{current: time.Unix(1_800_000_000, 0)}
	registry := prometheus.NewRegistry()
	exporter := newWithClock(registry, Config{
		Profile: deye.SinglePhase, PollInterval: 5 * time.Second,
		ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &inverterFake{
		snapshot: completeProfileRegisters(deye.SinglePhase),
		identity: map[int]uint16{0x0000: 0x0003, 0x000D: 0x6027, 0x000E: 0xC371},
	}
	return exporter, registry, clock, source
}

// scrapedFirmware does what a scrape does: publish, then gather.
func scrapedFirmware(t *testing.T, exporter *Exporter, registry *prometheus.Registry) map[string]string {
	t.Helper()
	exporter.Publish()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	versions := make(map[string]string)
	for _, family := range families {
		if family.GetName() != "deye_inverter_firmware_info" {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := make(map[string]string)
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if metric.GetGauge().GetValue() != 1 {
				t.Errorf("%v = %v, want 1", labels, metric.GetGauge().GetValue())
			}
			if previous, exists := versions[labels["component"]]; exists {
				t.Errorf("component %s has two versions, %s and %s", labels["component"], previous, labels["version"])
			}
			versions[labels["component"]] = labels["version"]
		}
	}
	return versions
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestFirmwareIsPublishedPerComponent(t *testing.T) {
	exporter, registry, _, _ := firmwareFixture(t)
	exporter.SetFirmware(map[string]uint16{"control_board": 0x6026, "comm_board": 0xC371})
	want := map[string]string{"control_board": "0x6026", "comm_board": "0xC371"}
	if got := scrapedFirmware(t, exporter, registry); !maps.Equal(got, want) {
		t.Fatalf("firmware = %v, want %v", got, want)
	}
}

func TestFirmwareUpdateReplacesTheOldVersion(t *testing.T) {
	exporter, registry, clock, source := firmwareFixture(t)
	exporter.SetFirmware(map[string]uint16{"control_board": 0x6026, "comm_board": 0xC371, "comm_board_field2": 0x0003})
	scrapedFirmware(t, exporter, registry)

	var log bytes.Buffer
	clock.current = clock.current.Add(firmwareRefreshInterval)
	exporter.pollAndLog(context.Background(), source, slog.New(slog.NewTextHandler(&log, nil)))

	want := map[string]string{"control_board": "0x6027", "comm_board": "0xC371"}
	if got := scrapedFirmware(t, exporter, registry); !maps.Equal(got, want) {
		t.Fatalf("firmware = %v, want %v", got, want)
	}
	for _, expected := range []string{"inverter firmware changed", "component=control_board", "previous=0x6026", "current=0x6027"} {
		if !strings.Contains(log.String(), expected) {
			t.Errorf("log %q lacks %q", log.String(), expected)
		}
	}
	if strings.Contains(log.String(), "component=comm_board ") {
		t.Errorf("log %q reports an unchanged component", log.String())
	}
}

func TestFirmwareIsRereadOnlyWhenDue(t *testing.T) {
	exporter, _, clock, source := firmwareFixture(t)
	exporter.SetFirmware(map[string]uint16{"control_board": 0x6026})

	exporter.pollAndLog(context.Background(), source, quietLogger())
	clock.current = clock.current.Add(firmwareRefreshInterval - time.Second)
	exporter.pollAndLog(context.Background(), source, quietLogger())
	if source.identityReads != 0 {
		t.Fatalf("identity read %d times before the interval passed", source.identityReads)
	}

	clock.current = clock.current.Add(time.Second)
	exporter.pollAndLog(context.Background(), source, quietLogger())
	exporter.pollAndLog(context.Background(), source, quietLogger())
	if source.identityReads != 1 {
		t.Fatalf("identity read %d times, want once per interval", source.identityReads)
	}
}

func TestFirmwareIsNotReadAfterAFailedPoll(t *testing.T) {
	exporter, _, clock, source := firmwareFixture(t)
	exporter.SetFirmware(map[string]uint16{"control_board": 0x6026})
	clock.current = clock.current.Add(firmwareRefreshInterval)

	source.snapshotErr = errors.New("inverter is restarting")
	exporter.pollAndLog(context.Background(), source, quietLogger())
	if source.identityReads != 0 {
		t.Fatal("identity was read although the inverter did not answer the poll")
	}

	source.snapshotErr = nil
	exporter.pollAndLog(context.Background(), source, quietLogger())
	if source.identityReads != 1 {
		t.Fatal("identity was not read on the first successful poll after an outage")
	}
}

func TestFailedFirmwareReadLeavesEverythingElseAlone(t *testing.T) {
	tests := []struct {
		name        string
		breakSource func(*inverterFake)
	}{
		{"transport error", func(source *inverterFake) { source.identityErr = errors.New("timeout") }},
		{"garbage while restarting", func(source *inverterFake) { source.identity = map[int]uint16{0x0000: 0, 0x000D: 0x1234} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			exporter, registry, clock, source := firmwareFixture(t)
			want := map[string]string{"control_board": "0x6026"}
			exporter.SetFirmware(map[string]uint16{"control_board": 0x6026})
			clock.current = clock.current.Add(firmwareRefreshInterval)
			test.breakSource(source)

			exporter.pollAndLog(context.Background(), source, quietLogger())
			exporter.pollAndLog(context.Background(), source, quietLogger())

			if got := scrapedFirmware(t, exporter, registry); !maps.Equal(got, want) {
				t.Errorf("firmware = %v, want the last known %v", got, want)
			}
			if source.identityReads != 1 {
				t.Errorf("identity read %d times, want no retry before the next interval", source.identityReads)
			}
			if up, _ := gatheredValue(t, registry, "deye_up"); up != 1 {
				t.Errorf("deye_up = %v, want 1", up)
			}
			if failures := labeledCounter(t, registry, "deye_exporter_polls_total", "error"); failures != 0 {
				t.Errorf("failed polls = %v, want 0", failures)
			}
		})
	}
}

func TestFirstFirmwareReadIsNotReportedAsAChange(t *testing.T) {
	exporter, registry, _, source := firmwareFixture(t)
	var log bytes.Buffer
	exporter.pollAndLog(context.Background(), source, slog.New(slog.NewTextHandler(&log, nil)))

	want := map[string]string{"control_board": "0x6027", "comm_board": "0xC371"}
	if got := scrapedFirmware(t, exporter, registry); !maps.Equal(got, want) {
		t.Fatalf("firmware = %v, want %v", got, want)
	}
	if strings.Contains(log.String(), "changed") {
		t.Errorf("log %q reports a change although no version was known before", log.String())
	}
}

const lifetimeLoad = "deye_total_load_consumption"

// threePhaseFixture is a unit whose energy counters change scale with its firmware. Its
// lifetime load is 132711 kWh, stored the way the given control board version stores it.
func threePhaseFixture(t *testing.T) (*Exporter, *prometheus.Registry, *fakeClock, *inverterFake) {
	t.Helper()
	clock := &fakeClock{current: time.Unix(1_800_000_000, 0)}
	registry := prometheus.NewRegistry()
	exporter := newWithClock(registry, Config{
		Profile: deye.ThreePhaseHV, PollInterval: 5 * time.Second,
		ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &inverterFake{}
	source.runFirmware(0x1066)
	return exporter, registry, clock, source
}

func (f *inverterFake) runFirmware(version uint16) {
	raw := uint32(1327110)
	if version >= 0x1098 {
		raw = 132711
	}
	f.snapshot = completeProfileRegisters(deye.ThreePhaseHV)
	f.snapshot[0x020F], f.snapshot[0x0210] = uint16(raw), uint16(raw>>16)
	f.identity = map[int]uint16{0x0000: 0x0006, 0x000F: version, 0x0012: 0xC054}
}

// pollAndScrape runs polls five seconds apart and returns the counter after each scrape,
// with -1 where the scrape did not have it.
func pollAndScrape(t *testing.T, exporter *Exporter, registry *prometheus.Registry, clock *fakeClock, source *inverterFake, polls int) []float64 {
	t.Helper()
	var scraped []float64
	for range polls {
		clock.current = clock.current.Add(5 * time.Second)
		exporter.pollAndLog(context.Background(), source, quietLogger())
		exporter.Cleanup()
		exporter.Publish()
		value, ok := gatheredValue(t, registry, lifetimeLoad)
		if !ok {
			value = -1
		}
		scraped = append(scraped, value)
	}
	return scraped
}

// An update takes the inverter offline and changes the counter's unit. Recording even one
// reading at the old scale would look like a counter reset and add the whole lifetime total
// to every increase computed across it.
func TestEnergyCounterDoesNotJumpAcrossAFirmwareUpdate(t *testing.T) {
	for _, update := range []struct {
		name     string
		from, to uint16
	}{{"upgrade", 0x1066, 0x1135}, {"downgrade", 0x1098, 0x1095}} {
		t.Run(update.name, func(t *testing.T) {
			exporter, registry, clock, source := threePhaseFixture(t)
			source.runFirmware(update.from)
			scraped := pollAndScrape(t, exporter, registry, clock, source, 4)

			source.snapshotErr = errors.New("inverter is restarting")
			scraped = append(scraped, pollAndScrape(t, exporter, registry, clock, source, 1)...)
			source.snapshotErr = nil
			source.runFirmware(update.to)
			scraped = append(scraped, pollAndScrape(t, exporter, registry, clock, source, 4)...)

			if last := scraped[len(scraped)-1]; last != 132711 {
				t.Errorf("lifetime load after the update = %v, want 132711", last)
			}
			for _, value := range scraped {
				if value != -1 && value != 132711 {
					t.Fatalf("scrapes = %v, want only 132711 or nothing", scraped)
				}
			}
		})
	}
}

// The same, when the first firmware read after the restart fails too.
func TestEnergyCountersWaitUntilTheFirmwareIsConfirmed(t *testing.T) {
	exporter, registry, clock, source := threePhaseFixture(t)
	pollAndScrape(t, exporter, registry, clock, source, 4)

	source.snapshotErr = errors.New("inverter is restarting")
	pollAndScrape(t, exporter, registry, clock, source, 1)
	source.snapshotErr = nil
	source.runFirmware(0x1135)
	source.identityErr = errors.New("timeout")
	readsBefore := source.identityReads
	scraped := pollAndScrape(t, exporter, registry, clock, source, 12)
	for _, value := range scraped {
		if value != -1 && value != 132711 {
			t.Fatalf("scrapes = %v, want only 132711 or nothing", scraped)
		}
	}
	if last := scraped[len(scraped)-1]; last != -1 {
		t.Errorf("lifetime load is still %v a minute after the last confirmed reading", last)
	}
	if reads := source.identityReads - readsBefore; reads != 12 {
		t.Errorf("identity read %d times, want a retry on every poll until it succeeds", reads)
	}
	if _, ok := gatheredValue(t, registry, "deye_battery_voltage"); !ok {
		t.Error("deye_battery_voltage was withheld although its scale does not depend on firmware")
	}
	if up, _ := gatheredValue(t, registry, "deye_up"); up != 1 {
		t.Errorf("deye_up = %v, want 1", up)
	}

	source.identityErr = nil
	scraped = pollAndScrape(t, exporter, registry, clock, source, 3)
	if last := scraped[len(scraped)-1]; last != 132711 {
		t.Errorf("lifetime load = %v once the firmware is known, want 132711", last)
	}
}

func TestStartupFirmwareChoosesTheScale(t *testing.T) {
	exporter, registry, clock, source := threePhaseFixture(t)
	source.runFirmware(0x1135)
	exporter.SetFirmware(map[string]uint16{"control_board": 0x1135})
	scraped := pollAndScrape(t, exporter, registry, clock, source, 3)
	if last := scraped[len(scraped)-1]; last != 132711 || source.identityReads != 0 {
		t.Errorf("lifetime load = %v after %d identity reads, want 132711 after none", last, source.identityReads)
	}
}

// Battery current is averaged, unlike the counters. One poll without a confirmed firmware must
// skip its sample, not empty the buffer: that would hide the current for a whole validation delay.
func TestBatteryCurrentKeepsItsBufferWhileTheFirmwareIsUnconfirmed(t *testing.T) {
	clock := &fakeClock{current: time.Unix(1_800_000_000, 0)}
	registry := prometheus.NewRegistry()
	exporter := newWithClock(registry, Config{
		Profile: deye.SinglePhase12To16K, PollInterval: 5 * time.Second,
		ValidationDelay: 15 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &inverterFake{
		snapshot: completeProfileRegisters(deye.SinglePhase12To16K),
		identity: map[int]uint16{0x0000: 0x0003, 0x000D: 0x9028},
	}
	source.snapshot[0x0036] = 10
	pollWithCurrent := func(raw uint16) float64 {
		t.Helper()
		source.snapshot[0x00BF] = raw
		pollAndScrape(t, exporter, registry, clock, source, 1)
		value, ok := gatheredValue(t, registry, "deye_battery_current")
		if !ok {
			return -1
		}
		return value
	}
	pollWithCurrent(100)
	pollWithCurrent(100)
	if got := pollWithCurrent(100); got != 10 {
		t.Fatalf("battery current = %v A before the failure, want 10", got)
	}

	source.snapshotErr = errors.New("timeout")
	pollWithCurrent(100)
	source.snapshotErr, source.identityErr = nil, errors.New("timeout")
	if got := pollWithCurrent(9999); got != 10 {
		t.Errorf("battery current = %v A while the firmware is unconfirmed, want the last confirmed 10", got)
	}
	if up, _ := gatheredValue(t, registry, "deye_up"); up != 1 {
		t.Errorf("deye_up = %v, want 1: a failed firmware read is not a failed poll", up)
	}

	source.identityErr = nil
	if got := pollWithCurrent(400); got != 20 {
		t.Errorf("battery current = %v A on the first confirmed poll, want 20, the average of 10, 10 and 40", got)
	}
}
