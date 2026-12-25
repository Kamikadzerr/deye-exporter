package deye

import "testing"

// seriesFor decodes a snapshot with every register at 0 except the named ones, and returns the
// series it produced.
func seriesFor(t *testing.T, profile Profile, registers map[int]uint16) map[string]float64 {
	t.Helper()
	snapshot := make(map[int]uint16)
	for _, metric := range profile.Metrics {
		for _, address := range metric.Registers {
			snapshot[int(address)] = 0
		}
	}
	for address, value := range registers {
		snapshot[address] = value
	}
	values, err := DecodeAll(profile, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func countPhase(profile Profile, values map[string]float64, phase string) (published, total int) {
	for _, metric := range profile.Metrics {
		if metric.Labels["phase"] != phase {
			continue
		}
		total++
		if _, ok := values[metric.SeriesKey()]; ok {
			published++
		}
	}
	return published, total
}

// A 230 V single-phase installation has one live wire, so its L2 registers can only read 0.
// The inverter says which kind it is in its Grid Type setting.
func TestL2IsPublishedOnlyWhereTheGridTypeHasIt(t *testing.T) {
	tests := []struct {
		name     string
		gridType uint16
		wantL2   bool
	}{
		{"single-phase", 0, false},
		{"split-phase 120/240 V", 1, true},
		{"two legs of three-phase 120/208 V", 2, true},
		{"single-phase 120 V", 3, false},
		{"undocumented value", 9, true},
	}
	for _, profile := range []Profile{SinglePhase, SinglePhase12To16K} {
		for _, test := range tests {
			t.Run(profile.Name+"/"+test.name, func(t *testing.T) {
				values := seriesFor(t, profile, map[int]uint16{0x011E: test.gridType, 0x0097: 0, 0x009B: 0})
				published, total := countPhase(profile, values, "l2")
				want := 0
				if test.wantL2 {
					want = total
				}
				if total == 0 || published != want {
					t.Errorf("published %d of %d L2 series, want %d", published, total, want)
				}
				wantOthers := -total
				for _, metric := range profile.Metrics {
					if metric.OnlyWhen == nil {
						wantOthers++
					}
				}
				if others := len(values) - published; others != wantOthers {
					t.Errorf("published %d series besides L2, want all %d", others, wantOthers)
				}
			})
		}
	}
}

// Without the register there is no evidence that L2 is unused, so it stays.
func TestL2StaysWhenTheGridTypeIsUnknown(t *testing.T) {
	values := seriesFor(t, SinglePhase, map[int]uint16{0x0097: 0, 0x009B: 0})
	if published, total := countPhase(SinglePhase, values, "l2"); published != total {
		t.Errorf("published %d of %d L2 series, want all", published, total)
	}
}

// 0x011E is not the grid type on three-phase units, where L2 is a real phase.
func TestThreePhaseAlwaysHasL2(t *testing.T) {
	values := seriesFor(t, ThreePhaseHV, map[int]uint16{0x011E: 0})
	if published, total := countPhase(ThreePhaseHV, values, "l2"); total == 0 || published != total {
		t.Errorf("published %d of %d L2 series, want all", published, total)
	}
}

func TestGridTypeIsReadWithTheValues(t *testing.T) {
	for _, profile := range []Profile{SinglePhase, SinglePhase12To16K} {
		for _, address := range []uint16{0x011E, 0x0097, 0x009B} {
			if !coveredByBlocks(profile, address) {
				t.Errorf("%s decides on 0x%04X but never reads it", profile.Name, address)
			}
		}
	}
}

// Grid type 0 is also what a unit reads that does not implement the register. Voltage on L2 is
// better evidence than that.
func TestL2StaysWhereItHasVoltage(t *testing.T) {
	for _, profile := range []Profile{SinglePhase, SinglePhase12To16K} {
		for _, voltage := range []int{0x0097, 0x009B} { // grid and inverter output, L2 to N
			registers := map[int]uint16{0x011E: 0, 0x0097: 0, 0x009B: 0}
			registers[voltage] = 1213
			values := seriesFor(t, profile, registers)
			if published, total := countPhase(profile, values, "l2"); published != total {
				t.Errorf("%s: voltage at 0x%04X, but only %d of %d L2 series are published", profile.Name, voltage, published, total)
			}
		}
	}
}
