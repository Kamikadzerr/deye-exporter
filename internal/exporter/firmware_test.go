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
}

func (f *inverterFake) Snapshot(context.Context) (map[int]uint16, error) {
	return f.snapshot, f.snapshotErr
}

func (f *inverterFake) Identity(context.Context) (map[int]uint16, error) {
	f.identityReads++
	return f.identity, f.identityErr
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
	want := map[string]string{"control_board": "0x6026", "comm_board": "0xC371"}
	exporter.SetFirmware(want)
	if got := scrapedFirmware(t, exporter, registry); !maps.Equal(got, want) {
		t.Fatalf("firmware = %v, want %v", got, want)
	}
}

func TestFirmwareUpdateReplacesTheOldVersion(t *testing.T) {
	exporter, registry, clock, source := firmwareFixture(t)
	exporter.SetFirmware(map[string]string{"control_board": "0x6026", "comm_board": "0xC371", "comm_board_field2": "0x0003"})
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
	exporter.SetFirmware(map[string]string{"control_board": "0x6026"})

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
	exporter.SetFirmware(map[string]string{"control_board": "0x6026"})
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
			exporter.SetFirmware(want)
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
