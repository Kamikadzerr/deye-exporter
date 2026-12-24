package deye

import (
	"math"
	"testing"
)

// decoded reads the series that starts at address through a profile, with every register the
// test does not name at 0. The unit is split-phase, so that it has every series.
func decoded(t *testing.T, profile Profile, address int, registers map[int]uint16) float64 {
	t.Helper()
	snapshot := make(map[int]uint16)
	for _, block := range profile.RegisterBlocks {
		for address := block[0]; address <= block[1]; address++ {
			snapshot[address] = registers[address]
		}
	}
	snapshot[gridTypeRegister] = 1
	values, err := DecodeAll(profile, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, metric := range profile.Metrics {
		if int(metric.Registers[0]) == address {
			value, ok := values[metric.SeriesKey()]
			if !ok {
				t.Fatalf("%s did not publish %s", profile.Name, metric.SeriesKey())
			}
			return value
		}
	}
	t.Fatalf("%s has no metric at 0x%04X", profile.Name, address)
	return 0
}

// Register 0x0036 states the unit of the AC power registers. It has to win over the rating:
// a 10 kW SG02LP1 reports 10 W steps, and a 12 kW SG01LP1 went from 1 W to 10 W in an update.
func TestSinglePhasePowerUnitComesFromTheInverter(t *testing.T) {
	tests := []struct {
		name        string
		profile     Profile
		unit        uint16
		wantPower   float64
		wantCurrent float64
	}{
		{"below 12 kW reporting 1 W", SinglePhase, 1, 123, 1.23},
		{"below 12 kW reporting 10 W", SinglePhase, 10, 1230, 12.3},
		{"12 kW and above reporting 1 W", SinglePhase12To16K, 1, 123, 1.23},
		{"12 kW and above reporting 10 W", SinglePhase12To16K, 10, 1230, 12.3},
		{"below 12 kW not reporting a unit", SinglePhase, 0, 123, 1.23},
		{"12 kW and above not reporting a unit", SinglePhase12To16K, 0, 1230, 12.3},
		{"below 12 kW with an unknown unit", SinglePhase, 7, 123, 1.23},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, address := range []int{0x00A7, 0x00A8, 0x00A9, 0x00AA, 0x00AB, 0x00B0, 0x00B1, 0x00B2} {
				got := decoded(t, test.profile, address, map[int]uint16{0x0036: test.unit, address: 123})
				if math.Abs(got-test.wantPower) > 1e-9 {
					t.Errorf("power at 0x%04X = %v, want %v", address, got, test.wantPower)
				}
			}
			current := decoded(t, test.profile, 0x00BF, map[int]uint16{0x0036: test.unit, 0x00BF: 123})
			if math.Abs(current-test.wantCurrent) > 1e-9 {
				t.Errorf("deye_battery_current = %v, want %v", current, test.wantCurrent)
			}
		})
	}
}

// Deye's document lists battery power among the registers the unit applies to, but a 16 kW and
// a 10 kW unit that report 10 W steps both keep it in 1 W. Inverter power is not listed.
func TestSinglePhasePowerUnitLeavesOtherPowersAlone(t *testing.T) {
	for _, address := range []int{0x00BE, 0x00AD, 0x00AF, 0x00BA} {
		if got := decoded(t, SinglePhase, address, map[int]uint16{0x0036: 10, address: 123}); got != 123 {
			t.Errorf("power at 0x%04X = %v with 10 W steps, want 123", address, got)
		}
	}
}

// home_assistant_solarman#651: battery current on a 16 kW unit went from 0.01 A to 0.1 A when
// its control board moved from 0x9022 to 0x9027.
func TestLargeSinglePhaseBatteryCurrentFollowsFirmware(t *testing.T) {
	for _, test := range []struct {
		version uint16
		want    float64
	}{{0x9022, 12.34}, {0x9026, 12.34}, {0x9027, 123.4}, {0x9028, 123.4}, {0x3388, 123.4}, {0xB028, 123.4}} {
		profile := SinglePhase12To16K.ForFirmware(map[string]uint16{"control_board": test.version})
		registers := map[int]uint16{0x0036: 10, 0x00BF: 1234, 0x00A9: 5}
		if got := decoded(t, profile, 0x00BF, registers); math.Abs(got-test.want) > 1e-9 {
			t.Errorf("firmware 0x%04X: battery current = %v, want %v", test.version, got, test.want)
		}
		if got := decoded(t, profile, 0x00A9, registers); got != 50 {
			t.Errorf("firmware 0x%04X: grid power = %v, want 50", test.version, got)
		}
	}
	// SinglePhase shares the unit scales and defaults to 0.01 A, so damage to them shows here.
	for _, profile := range []Profile{SinglePhase12To16K, SinglePhase} {
		if got := decoded(t, profile, 0x00BF, map[int]uint16{0x0036: 10, 0x00BF: 1234}); math.Abs(got-123.4) > 1e-9 {
			t.Errorf("deriving a profile for old firmware changed %s: battery current = %v, want 123.4", profile.Name, got)
		}
	}
}

// Newer firmware keeps the generator's SOC in the high byte of the slot SOC registers.
func TestTimeOfUseSOCIgnoresTheGeneratorByte(t *testing.T) {
	for _, address := range []int{0x010C, 0x010D, 0x010E, 0x010F, 0x0110, 0x0111} {
		for raw, want := range map[uint16]float64{0x0064: 100, 0x1428: 40} {
			if got := decoded(t, SinglePhase, address, map[int]uint16{address: raw}); got != want {
				t.Errorf("SOC at 0x%04X = %v for raw 0x%04X, want %v", address, got, raw, want)
			}
		}
	}
}

// Both units must cover the same registers, or switching units would leave one behind, and
// every profile that uses them has to read the unit in the same snapshot.
func TestUnitScalesAreCompleteAndReadWithTheValues(t *testing.T) {
	for register := range singlePhaseUnitScales[10] {
		if _, ok := singlePhaseUnitScales[1][register]; !ok {
			t.Errorf("0x%04X has a scale for 10 W steps but not for 1 W", register)
		}
	}
	if small, large := len(singlePhaseUnitScales[1]), len(singlePhaseUnitScales[10]); small != large {
		t.Errorf("%d registers scaled for 1 W steps and %d for 10 W", small, large)
	}
	for _, metric := range SinglePhase.Metrics {
		if scale, ok := singlePhaseUnitScales[1][metric.Registers[0]]; ok && scale != metric.Scale {
			t.Errorf("%s: scale %v for 1 W steps differs from the SG04LP1 catalog's %v", metric.SeriesKey(), scale, metric.Scale)
		}
	}
	for _, name := range ProfileNames() {
		profile, err := ProfileByName(name)
		if err != nil {
			t.Fatal(err)
		}
		read := false
		for _, block := range profile.RegisterBlocks {
			read = read || (block[0] <= acPowerUnitRegister && acPowerUnitRegister <= block[1])
		}
		if len(profile.UnitScales) > 0 && !read {
			t.Errorf("%s scales by the power unit but does not read 0x%04X", name, acPowerUnitRegister)
		}
	}
}
