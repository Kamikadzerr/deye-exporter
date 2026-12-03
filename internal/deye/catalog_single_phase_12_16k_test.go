package deye

import (
	"math"
	"testing"
)

// Raw registers read in one Modbus exchange from a 16 kW single-phase unit at night:
// importing about 3 kW from the grid, battery full and trickle-charging, no PV. The
// identity part carries only the device type and the rating; the serial number registers
// are deliberately left out.
var singlePhase16KSnapshot = map[int]uint16{
	0x0000: 0x0003,                 // single-phase hybrid
	0x0010: 0x7100, 0x0011: 0x0002, // rated power 160000 x 0.1 W = 16 kW
	0x0096: 0x0854, // grid voltage 213.2 V
	0x00A0: 0x05A1, // grid current 14.41 A
	0x00A4: 0x0064, // inverter output current 1.00 A
	0x00A7: 0x0135, // internal CT power
	0x00A9: 0x0135, // total grid power
	0x00AA: 0xFECC, // external CT power
	0x00AD: 0xFF91, // inverter power -111 W
	0x00AF: 0xFF91, // total inverter power -111 W
	0x00B0: 0x012A, // load power
	0x00B2: 0x012A, // total load power
	0x00B7: 0x1551, // battery voltage 54.57 V
	0x00BE: 0xFFDB, // battery power -37 W
	0x00BF: 0xFFFA, // battery current
}

// The rating registers of the 8 kW SG04LP1 the original single-phase map was verified on.
var singlePhase8KIdentity = map[int]uint16{0x0000: 0x0003, 0x0010: 0x3880, 0x0011: 0x0001}

func decodeSeries(t *testing.T, profile Profile, registers map[int]uint16, name string, labels map[string]string) float64 {
	t.Helper()
	for _, metric := range profile.Metrics {
		if metric.Name != name || !sameLabels(metric.Labels, labels) {
			continue
		}
		value, err := Decode(metric, registers)
		if err != nil {
			t.Fatalf("%s: Decode(%s%v) error = %v", profile.Name, name, labels, err)
		}
		return value
	}
	t.Fatalf("%s: no series %s%v", profile.Name, name, labels)
	return 0
}

// physicsResiduals checks the decoded snapshot against relations that must hold whatever
// the register map says: grid power is grid voltage times grid current; with no PV and an
// idle battery the grid feeds the load plus the inverter's own draw; the external CT sees
// the grid from the other side; battery power is battery voltage times battery current.
type physicsResiduals struct {
	gridPowerVsVoltageCurrent float64 // |V*I - P| / P
	gridMinusLoadVsInverter   float64 // |(grid - load) - inverter draw| in W
	externalCTVsGrid          float64 // |external CT + grid| / grid
	batteryPowerVsVoltCurrent float64 // |V*I - P| / |P|
}

func residuals(t *testing.T, profile Profile) physicsResiduals {
	t.Helper()
	l1 := map[string]string{"phase": "l1"}
	gridVoltage := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_grid_voltage", l1)
	gridCurrent := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_grid_current", l1)
	gridPower := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_total_grid_power", nil)
	externalCT := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_external_ct_power", l1)
	loadPower := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_total_load_power", nil)
	inverterPower := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_total_power", nil)
	batteryVoltage := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_battery_voltage", nil)
	batteryCurrent := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_battery_current", nil)
	batteryPower := decodeSeries(t, profile, singlePhase16KSnapshot, "deye_battery_power", nil)
	return physicsResiduals{
		gridPowerVsVoltageCurrent: math.Abs(gridVoltage*gridCurrent-gridPower) / gridPower,
		gridMinusLoadVsInverter:   math.Abs((gridPower - loadPower) - math.Abs(inverterPower)),
		externalCTVsGrid:          math.Abs(externalCT+gridPower) / gridPower,
		batteryPowerVsVoltCurrent: math.Abs(batteryVoltage*batteryCurrent-batteryPower) / math.Abs(batteryPower),
	}
}

func TestSinglePhase12To16KDecodesLiveSnapshotConsistently(t *testing.T) {
	profile, err := ResolveProfile(AutoProfile, singlePhase16KSnapshot)
	if err != nil {
		t.Fatalf("ResolveProfile() error = %v", err)
	}
	if profile.Name != SinglePhase12To16K.Name {
		t.Fatalf("auto chose %q for a 16 kW single-phase unit, want %q", profile.Name, SinglePhase12To16K.Name)
	}
	got := residuals(t, profile)
	if got.gridPowerVsVoltageCurrent > 0.05 {
		t.Errorf("grid V*I disagrees with grid power by %.0f%%", 100*got.gridPowerVsVoltageCurrent)
	}
	if got.gridMinusLoadVsInverter > 20 {
		t.Errorf("grid - load differs from the inverter's own draw by %.0f W", got.gridMinusLoadVsInverter)
	}
	if got.externalCTVsGrid > 0.05 {
		t.Errorf("external CT disagrees with grid power by %.0f%%", 100*got.externalCTVsGrid)
	}
	// Battery current is reported in 0.1 A steps and reads -6 here, so one step is ~8%.
	if got.batteryPowerVsVoltCurrent > 0.20 {
		t.Errorf("battery V*I disagrees with battery power by %.0f%%", 100*got.batteryPowerVsVoltCurrent)
	}
}

// The same snapshot through the SG04LP1 map is the bug this profile exists for: grid,
// CT and load power come out ten times too small and battery current ten times too
// small, while every value still looks plausible on a dashboard.
func TestSinglePhaseMapMisreadsTheLargerUnit(t *testing.T) {
	got := residuals(t, SinglePhase)
	if got.gridPowerVsVoltageCurrent < 5 {
		t.Errorf("SG04LP1 map unexpectedly agrees with grid V*I (residual %.2f)", got.gridPowerVsVoltageCurrent)
	}
	if got.batteryPowerVsVoltCurrent < 0.8 {
		t.Errorf("SG04LP1 map unexpectedly agrees with battery V*I (residual %.2f)", got.batteryPowerVsVoltCurrent)
	}
}

// Only the registers whose scaling was verified to differ may differ, and only the metrics
// verified to carry no reading may be missing. Everything else must stay identical to the
// SG04LP1 map, so the larger profile cannot drift from it.
func TestSinglePhase12To16KDiffersOnlyInVerifiedScales(t *testing.T) {
	want := map[uint16]float64{
		0x00A7: 10, 0x00A8: 10, // internal CT power
		0x00A9: 10,             // total grid power
		0x00AA: 10, 0x00AB: 10, // external CT power
		0x00B0: 10, 0x00B1: 10, // load power
		0x00B2: 10,  // total load power
		0x00BF: 0.1, // battery current
	}
	// 0x005A reads a constant -50.5 degrees C on the verified unit. The AC heatsink
	// (0x005B) is live there and must stay.
	omitted := map[string]bool{"deye_dc_temperature": true}

	baseNames := map[string]bool{}
	for _, metric := range SinglePhase.Metrics {
		baseNames[metric.Name] = true
	}
	for name := range omitted {
		if !baseNames[name] {
			t.Fatalf("omitted metric %q is not in the SG04LP1 map, so leaving it out hides nothing", name)
		}
	}
	larger := map[string]Metric{}
	for _, metric := range SinglePhase12To16K.Metrics {
		larger[metric.SeriesKey()] = metric
	}
	if got, wantCount := len(SinglePhase12To16K.Metrics), len(SinglePhase.Metrics)-len(omitted); got != wantCount {
		t.Fatalf("metric count %d, want %d (the SG04LP1 map minus %d omitted)", got, wantCount, len(omitted))
	}

	rescaled := map[uint16]bool{}
	for _, base := range SinglePhase.Metrics {
		metric, published := larger[base.SeriesKey()]
		if omitted[base.Name] {
			if published {
				t.Errorf("%s is published, but its register carries no reading on these units", base.Name)
			}
			continue
		}
		if !published {
			t.Errorf("%s is missing from %q without evidence", base.Name, SinglePhase12To16K.Name)
			continue
		}
		if metric.Rule != base.Rule || metric.Aggregation != base.Aggregation || metric.Offset != base.Offset ||
			len(metric.Registers) != len(base.Registers) || metric.Registers[0] != base.Registers[0] {
			t.Fatalf("%s differs from the SG04LP1 map beyond its scale", base.Name)
		}
		if scale, ok := want[base.Registers[0]]; ok && len(base.Registers) == 1 {
			rescaled[base.Registers[0]] = true
			if metric.Scale != scale {
				t.Errorf("%s register 0x%04X scale = %v, want %v", base.Name, base.Registers[0], metric.Scale, scale)
			}
			continue
		}
		if metric.Scale != base.Scale {
			t.Errorf("%s register 0x%04X scale = %v differs from the SG04LP1 %v without evidence",
				base.Name, base.Registers[0], metric.Scale, base.Scale)
		}
	}
	for register := range want {
		if !rescaled[register] {
			t.Errorf("register 0x%04X is listed as rescaled but no metric reads it", register)
		}
	}
}
