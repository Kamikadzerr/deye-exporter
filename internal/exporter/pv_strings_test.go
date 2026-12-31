package exporter

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

// The reported number of inputs is verified on one unit only, so power on an input above it is
// better evidence than the number.
func TestSpareInputAppearsOnceItProducesPower(t *testing.T) {
	profile, err := deye.ThreePhaseHV.WithPVStrings(deye.PVStrings{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{current: time.Unix(1_800_000_000, 0)}
	registry := prometheus.NewRegistry()
	exporter := newWithClock(registry, Config{
		Profile: profile, PollInterval: 5 * time.Second,
		ValidationDelay: 5 * time.Second, MetricExpiration: 45 * time.Second,
	}, clock.Now)
	source := &inverterFake{snapshot: completeProfileRegisters(profile), identity: map[int]uint16{0x0000: 0x0006, 0x000F: 0x1135}}
	source.snapshot[0x02AA] = 12 // 1.2 V of noise on the spare input
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	inputs := func(power uint16) (third, spare int) {
		t.Helper()
		source.snapshot[0x02A3] = power
		clock.current = clock.current.Add(5 * time.Second)
		if err := exporter.Poll(context.Background(), source, logger); err != nil {
			t.Fatal(err)
		}
		exporter.Publish()
		for _, name := range []string{"deye_pv_power", "deye_pv_voltage", "deye_pv_current"} {
			if _, ok := labelledValue(t, registry, name, "3"); ok {
				third++
			}
			if _, ok := labelledValue(t, registry, name, "4"); ok {
				spare++
			}
		}
		return third, spare
	}
	for _, step := range []struct {
		power     uint16
		wantSpare int
	}{{0, 0}, {0, 0}, {5, 3}, {0, 3}, {0, 3}} {
		if third, spare := inputs(step.power); third != 3 || spare != step.wantSpare {
			t.Fatalf("with raw power %d: input 3 has %d series, input 4 has %d, want 3 and %d", step.power, third, spare, step.wantSpare)
		}
	}
	if warnings := strings.Count(log.String(), "level=WARN"); warnings != 1 {
		t.Errorf("%d warnings, want 1:\n%s", warnings, log.String())
	}
}
