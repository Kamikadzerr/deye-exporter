package deye

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func TestMetricCatalog(t *testing.T) {
	// Counts are pinned so adding or removing a metric is a deliberate edit.
	for _, test := range []struct {
		profile Profile
		want    int
	}{
		{SinglePhase, 84},
		{SinglePhase12To16K, 84},
		{ThreePhaseHV, 70},
	} {
		t.Run(test.profile.Name, func(t *testing.T) {
			if got := len(test.profile.Metrics); got != test.want {
				t.Fatalf("len(Metrics) = %d, want %d", got, test.want)
			}
			if len(test.profile.DeviceTypes) == 0 {
				t.Fatalf("profile %q declares no device types, so it cannot be verified", test.profile.Name)
			}
			// Names are deliberately shared by labelled series; uniqueness is asserted on
			// the full series key in TestMetricsSharingANameShareLabelKeys.
			for _, metric := range test.profile.Metrics {
				if len(metric.Registers) == 0 {
					t.Fatalf("metric %q has no registers", metric.Name)
				}
				if metric.Scale == 0 {
					t.Fatalf("metric %q has zero scale, which publishes a constant 0", metric.Name)
				}
				for _, address := range metric.Registers {
					if !coveredByBlocks(test.profile, address) {
						t.Fatalf("metric %q register 0x%04X is outside %q snapshot blocks",
							metric.Name, address, test.profile.Name)
					}
				}
			}
			for _, block := range test.profile.RegisterBlocks {
				if span := block[1] - block[0] + 1; span > maxRegistersPerRequest {
					t.Logf("block 0x%04X-0x%04X spans %d registers and will be chunked",
						block[0], block[1], span)
				}
			}
		})
	}
}

func TestBatteryLimitRegisterMaps(t *testing.T) {
	tests := []struct {
		name            string
		singleRegister  uint16
		singleScale     float64
		threeRegister   uint16
		threePhaseScale float64
	}{
		{"deye_battery_capacity_ah", 0x00CC, 1, 0x0250, 1},
		{"deye_battery_configured_capacity_ah", 0x00CC, 1, 0x0066, 1},
		{"deye_battery_max_charge_current", 0x00D2, 1, 0x006C, 1},
		{"deye_battery_max_discharge_current", 0x00D3, 1, 0x006D, 1},
		{"deye_battery_shutdown_soc", 0x00D9, 1, 0x0073, 1},
		{"deye_battery_restart_soc", 0x00DA, 1, 0x0074, 1},
		{"deye_battery_low_soc", 0x00DB, 1, 0x0075, 1},
		{"deye_bms_charge_voltage_limit", 0x0138, 0.01, 0x00D2, 0.1},
		{"deye_bms_discharge_voltage_limit", 0x0139, 0.01, 0x00D3, 0.1},
		{"deye_bms_allowed_charge_current", 0x013A, 1, 0x00D4, 1},
		{"deye_bms_allowed_discharge_current", 0x013B, 1, 0x00D5, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, profileTest := range []struct {
				profile  Profile
				register uint16
				scale    float64
			}{
				{SinglePhase, test.singleRegister, test.singleScale},
				{ThreePhaseHV, test.threeRegister, test.threePhaseScale},
			} {
				metric := metricByNameInProfile(t, profileTest.profile, test.name)
				if want := []uint16{profileTest.register}; !slices.Equal(metric.Registers, want) {
					t.Errorf("%s registers = %#X, want %#X", profileTest.profile.Name, metric.Registers, want)
				}
				if metric.Scale != profileTest.scale {
					t.Errorf("%s scale = %v, want %v", profileTest.profile.Name, metric.Scale, profileTest.scale)
				}
				if metric.Aggregation != Latest {
					t.Errorf("%s aggregation = %v, want Latest", profileTest.profile.Name, metric.Aggregation)
				}
			}
		})
	}
}

// Prometheus requires every series sharing a metric name to carry the same label keys.
// Violating it panics at registration, so catch it here instead.
func TestMetricsSharingANameShareLabelKeys(t *testing.T) {
	for _, name := range ProfileNames() {
		profile, err := ProfileByName(name)
		if err != nil {
			t.Fatalf("ProfileByName(%q) error = %v", name, err)
		}
		t.Run(name, func(t *testing.T) {
			keysByName := map[string]string{}
			seriesKeys := map[string]bool{}
			for _, metric := range profile.Metrics {
				joined := strings.Join(metric.LabelKeys(), ",")
				if previous, seen := keysByName[metric.Name]; seen && previous != joined {
					t.Fatalf("metric %q declares label keys [%s] and [%s]", metric.Name, previous, joined)
				}
				keysByName[metric.Name] = joined
				if seriesKeys[metric.SeriesKey()] {
					t.Fatalf("duplicate series for %q with labels %v", metric.Name, metric.Labels)
				}
				seriesKeys[metric.SeriesKey()] = true
			}
		})
	}
}

// Both profiles must agree on how a phase is spelled, otherwise a dashboard legend has to
// special-case each one and the whole point of the label is lost.
func TestPhaseLabelValuesAreConsistent(t *testing.T) {
	allowed := map[string]bool{"l1": true, "l2": true, "l3": true, "combined": true}
	for _, name := range ProfileNames() {
		profile, _ := ProfileByName(name)
		for _, metric := range profile.Metrics {
			if phase, ok := metric.Labels["phase"]; ok && !allowed[phase] {
				t.Errorf("%s: metric %q uses unexpected phase %q", name, metric.Name, phase)
			}
			if index, ok := metric.Labels["string"]; ok && (index < "1" || index > "8") {
				t.Errorf("%s: metric %q uses unexpected string index %q", name, metric.Name, index)
			}
		}
	}
}

// Profiles may share a device type only when the inverter's rating tells them apart:
// both must read the rating from the same registers, their rating ranges must not
// overlap, and exactly one must have no lower bound so an unreadable rating still has a
// deterministic answer. Anything looser and verification cannot tell an operator which
// profile to pick.
func TestProfilesSharingADeviceTypeAreSeparatedByRating(t *testing.T) {
	byDeviceType := map[uint16][]Profile{}
	for _, name := range ProfileNames() {
		profile, err := ProfileByName(name)
		if err != nil {
			t.Fatalf("ProfileByName(%q) error = %v", name, err)
		}
		for _, deviceType := range profile.DeviceTypes {
			byDeviceType[deviceType] = append(byDeviceType[deviceType], profile)
		}
	}
	for deviceType, sharing := range byDeviceType {
		if len(sharing) < 2 {
			continue
		}
		unbounded := 0
		for index, profile := range sharing {
			if len(profile.RatedPowerRegisters) != 2 || !slices.Equal(profile.RatedPowerRegisters, sharing[0].RatedPowerRegisters) {
				t.Fatalf("device type 0x%04X: %q does not read the rating from the same registers as %q",
					deviceType, profile.Name, sharing[0].Name)
			}
			if profile.MinRatedPowerW == 0 {
				unbounded++
			}
			for _, other := range sharing[index+1:] {
				if ratingRangesOverlap(profile, other) {
					t.Fatalf("device type 0x%04X: rating ranges of %q and %q overlap", deviceType, profile.Name, other.Name)
				}
			}
		}
		if unbounded != 1 {
			t.Fatalf("device type 0x%04X: %d profiles have no lower rating bound, want exactly 1", deviceType, unbounded)
		}
	}
}

func ratingRangesOverlap(first, second Profile) bool {
	upper := func(profile Profile) float64 {
		if profile.MaxRatedPowerW == 0 {
			return math.Inf(1)
		}
		return profile.MaxRatedPowerW
	}
	return first.MinRatedPowerW < upper(second) && second.MinRatedPowerW < upper(first)
}

func TestProfileByNameRejectsUnknown(t *testing.T) {
	if _, err := ProfileByName("two-phase"); err == nil {
		t.Fatal("ProfileByName() error = nil, want unknown profile error")
	}
}

// The lifetime import counter is 32-bit, but 0x004F between its two halves belongs to
// grid frequency, so its register pair is deliberately not contiguous. Both definitions
// are pinned here because collapsing the pair to 0x004E alone silently caps the counter
// at 6553.5 kWh, and "correcting" it to 0x004E/0x004F silently breaks frequency.
func TestTotalEnergyBoughtSpansNonContiguousRegisters(t *testing.T) {
	bought := metricByName(t, "deye_total_energy_bought")
	if bought.Rule != RuleUnsigned32 {
		t.Fatalf("deye_total_energy_bought rule = %d, want RuleUnsigned32 (%d)", bought.Rule, RuleUnsigned32)
	}
	if want := []uint16{0x004E, 0x0050}; !slices.Equal(bought.Registers, want) {
		t.Fatalf("deye_total_energy_bought registers = %#X, want %#X", bought.Registers, want)
	}
	frequency := metricByName(t, "deye_grid_frequency")
	if want := []uint16{0x004F}; !slices.Equal(frequency.Registers, want) {
		t.Fatalf("deye_grid_frequency registers = %#X, want %#X", frequency.Registers, want)
	}
}

// Despite its community name, 0x003F/0x0040 is not grid export: it is the inverter's net
// lifetime AC energy, rising while the inverter delivers and falling while it draws from
// the AC side to charge the battery. On units without PV it is legitimately negative, and
// its change matches load minus bought plus sold. These registers read -1453.0 kWh on a
// live 8 kW unit with no PV. Decoding them unsigned to "fix" the sign would publish
// about 429 million kWh.
func TestTotalGridProductionIsSignedNetInverterEnergy(t *testing.T) {
	metric := metricByName(t, "deye_total_grid_production")
	value, err := Decode(metric, map[int]uint16{0x003F: 0xC73E, 0x0040: 0xFFFF})
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if math.Abs(value-(-1453)) > 1e-9 {
		t.Fatalf("deye_total_grid_production = %v, want -1453 (a net drain on a unit without PV)", value)
	}
}

func metricByName(t *testing.T, name string) Metric {
	t.Helper()
	return metricByNameInProfile(t, SinglePhase, name)
}

func metricByNameInProfile(t *testing.T, profile Profile, name string) Metric {
	t.Helper()
	for _, metric := range profile.Metrics {
		if metric.Name == name {
			return metric
		}
	}
	t.Fatalf("metric %q not found in %q catalog", name, profile.Name)
	return Metric{}
}

func coveredByBlocks(profile Profile, address uint16) bool {
	for _, block := range profile.RegisterBlocks {
		if int(address) >= block[0] && int(address) <= block[1] {
			return true
		}
	}
	return false
}
