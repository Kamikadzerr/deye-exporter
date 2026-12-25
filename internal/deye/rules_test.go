package deye

import (
	"strings"
	"testing"
)

func TestConditionNeedsTheRegister(t *testing.T) {
	condition := Condition{Register: 0x011E, Values: []uint16{0, 3}}
	for _, test := range []struct {
		name      string
		registers map[int]uint16
		want      bool
	}{
		{"missing", map[int]uint16{}, false},
		{"first value", map[int]uint16{0x011E: 0}, true},
		{"second value", map[int]uint16{0x011E: 3}, true},
		{"other value", map[int]uint16{0x011E: 1}, false},
	} {
		if got := condition.holds(test.registers); got != test.want {
			t.Errorf("%s: holds() = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestConditionMasks(t *testing.T) {
	condition := Condition{Register: 0x0146, Mask: 0x0001, Values: []uint16{1}}
	if !condition.holds(map[int]uint16{0x0146: 0x2601}) {
		t.Error("0x2601 with mask 1 does not match 1")
	}
	if condition.holds(map[int]uint16{0x0146: 0x2600}) {
		t.Error("0x2600 with mask 1 matches 1")
	}
}

func TestOmissionNeedsEveryCondition(t *testing.T) {
	power := avg("deye_power", "", "W", RuleUnsigned16, 1, 0, 0x0001)
	voltage := avg("deye_voltage", "", "V", RuleUnsigned16, 1, 0, 0x0002)
	profile := Profile{
		Metrics: []Metric{power, voltage},
		Omissions: []Omission{{
			Reason: "test",
			When:   []Condition{{Register: 0x0010, Values: []uint16{1}}, {Register: 0x0011, Values: []uint16{1}}},
			Covers: coversNames("deye_power"),
		}},
	}
	for _, test := range []struct {
		first, second uint16
		wantPower     bool
	}{{0, 0, true}, {1, 0, true}, {0, 1, true}, {1, 1, false}} {
		values, err := DecodeAll(profile, map[int]uint16{0x0001: 5, 0x0002: 6, 0x0010: test.first, 0x0011: test.second})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := values["deye_power"]; ok != test.wantPower {
			t.Errorf("conditions %d and %d: power published = %v, want %v", test.first, test.second, ok, test.wantPower)
		}
		if values["deye_voltage"] != 6 {
			t.Errorf("conditions %d and %d: voltage = %v, want 6", test.first, test.second, values["deye_voltage"])
		}
	}
}

func TestOnlyWhenNeedsItsCondition(t *testing.T) {
	metric := avg("deye_power", "", "W", RuleUnsigned16, 1, 0, 0x0001)
	metric.OnlyWhen = &Condition{Register: 0x0010, Values: []uint16{1}}
	profile := Profile{Metrics: []Metric{metric}}
	for _, test := range []struct {
		name      string
		registers map[int]uint16
		want      bool
	}{
		{"holds", map[int]uint16{0x0001: 5, 0x0010: 1}, true},
		{"other value", map[int]uint16{0x0001: 5, 0x0010: 2}, false},
		{"setting missing", map[int]uint16{0x0001: 5}, false},
	} {
		values, err := DecodeAll(profile, test.registers)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := values["deye_power"]; ok != test.want {
			t.Errorf("%s: published = %v, want %v", test.name, ok, test.want)
		}
	}
}

func TestCovers(t *testing.T) {
	soc := latest("deye_battery_soc", "", "%", RuleUnsigned16, 1, 0, 0x0001)
	second := avg("deye_grid_voltage", "", "V", RuleUnsigned16, 1, 0, 0x0002).labelled("phase", "l2")
	for _, test := range []struct {
		name        string
		covers      func(Metric) bool
		soc, second bool
	}{
		{"names", coversNames("deye_battery_soc", "deye_other"), true, false},
		{"prefixes", coversPrefixes("deye_battery_", "deye_bms_"), true, false},
		{"label", coversLabel("phase", "l2"), false, true},
	} {
		if test.covers(soc) != test.soc || test.covers(second) != test.second {
			t.Errorf("%s: covers = %v and %v, want %v and %v", test.name, test.covers(soc), test.covers(second), test.soc, test.second)
		}
	}
}

// published reports which of the profile's metrics a snapshot produces, by series key.
func published(t *testing.T, profile Profile, registers map[int]uint16) map[string]bool {
	t.Helper()
	keys := make(map[string]bool)
	for key := range seriesFor(t, profile, registers) {
		keys[key] = true
	}
	return keys
}

// expectAbsent checks that exactly the metrics chosen by absent are missing. The smart load
// metric has a condition of its own and is left to TestGeneratorPortNamesItsPower.
func expectAbsent(t *testing.T, profile Profile, registers map[int]uint16, absent func(Metric) bool) {
	t.Helper()
	keys := published(t, profile, registers)
	for _, metric := range profile.Metrics {
		if metric.Name == "deye_smart_load_power" {
			continue
		}
		if want := !absent(metric); keys[metric.SeriesKey()] != want {
			t.Errorf("%s with %v: %s %v published = %v, want %v", profile.Name, registers, metric.Name, metric.Labels, !want, want)
		}
	}
}

func nothing(Metric) bool { return false }

func TestGridConnectedReadsTheRelay(t *testing.T) {
	for _, test := range []struct {
		profile  Profile
		register int
		raw      uint16
		want     float64
	}{
		{SinglePhase, 0x00C2, 0, 0},
		{SinglePhase, 0x00C2, 1, 1},
		{SinglePhase12To16K, 0x00C2, 1, 1},
		{ThreePhaseHV, 0x0228, 7, 1},
		{ThreePhaseHV, 0x0228, 3, 0},
		{ThreePhaseHV, 0x0228, 4, 1},
	} {
		values := seriesFor(t, test.profile, map[int]uint16{test.register: test.raw})
		if got, ok := values["deye_grid_connected"]; !ok || got != test.want {
			t.Errorf("%s: relay register %d gives %v (published %v), want %v", test.profile.Name, test.raw, got, ok, test.want)
		}
	}
}

func TestGeneratorPortNamesItsPower(t *testing.T) {
	for _, family := range []struct {
		profile     Profile
		port, power int
	}{{SinglePhase, 0x00EB, 0x00A6}, {SinglePhase12To16K, 0x00EB, 0x00A6}, {ThreePhaseHV, 0x0085, 0x029B}} {
		for _, test := range []struct {
			name          string
			registers     map[int]uint16
			wantSmartLoad bool
		}{
			{"generator", map[int]uint16{family.port: 0, family.power: 1200}, false},
			{"smart load", map[int]uint16{family.port: 1, family.power: 1200}, true},
			{"micro-inverter", map[int]uint16{family.port: 2, family.power: 1200}, false},
			{"unknown value", map[int]uint16{family.port: 9, family.power: 1200}, false},
			{"setting missing", map[int]uint16{family.power: 1200}, false},
		} {
			present, absent := "deye_micro_inverter_power", "deye_smart_load_power"
			if test.wantSmartLoad {
				present, absent = absent, present
			}
			values := seriesFor(t, family.profile, test.registers)
			if values[present] != 1200 {
				t.Errorf("%s, %s: %s = %v, want 1200", family.profile.Name, test.name, present, values[present])
			}
			if value, ok := values[absent]; ok {
				t.Errorf("%s, %s: %s is published as %v", family.profile.Name, test.name, absent, value)
			}
		}
	}
}

func TestBatteryMetricsFollowTheControlMode(t *testing.T) {
	limits := coversNames("deye_battery_shutdown_soc", "deye_battery_restart_soc", "deye_battery_low_soc")
	battery := func(metric Metric) bool {
		for _, prefix := range []string{"deye_battery_", "deye_bms_", "deye_daily_battery_", "deye_total_battery_"} {
			if strings.HasPrefix(metric.Name, prefix) {
				return true
			}
		}
		return false
	}
	for _, family := range []struct {
		profile  Profile
		register int
	}{{SinglePhase, 0x00D5}, {SinglePhase12To16K, 0x00D5}, {ThreePhaseHV, 0x006F}} {
		expectAbsent(t, family.profile, nil, nothing)
		expectAbsent(t, family.profile, map[int]uint16{family.register: 1}, nothing)
		expectAbsent(t, family.profile, map[int]uint16{family.register: 9}, nothing)
		expectAbsent(t, family.profile, map[int]uint16{family.register: 0}, limits)
		expectAbsent(t, family.profile, map[int]uint16{family.register: 2}, battery)
	}
}

// The inverter then has no sensor to read, and its register holds 0 like a real 0 W.
func TestExternalSensorIsLeftOutWithoutItsMeter(t *testing.T) {
	external := coversNames("deye_external_ct_power")
	for _, profile := range []Profile{SinglePhase, SinglePhase12To16K} {
		expectAbsent(t, profile, map[int]uint16{0x0146: 0x2601, 0x0065: 8}, external)
		expectAbsent(t, profile, map[int]uint16{0x0146: 0x2601, 0x0065: 12}, external)
		expectAbsent(t, profile, map[int]uint16{0x0146: 0x2600, 0x0065: 8}, nothing)
		expectAbsent(t, profile, map[int]uint16{0x0146: 0x2601, 0x0065: 0}, nothing)
		expectAbsent(t, profile, map[int]uint16{0x0146: 0x2601, 0x0065: 4}, nothing)
	}
	expectAbsent(t, ThreePhaseHV, map[int]uint16{0x0146: 0x2601, 0x0065: 8}, nothing)
}

func TestEveryRuleReadsItsRegisters(t *testing.T) {
	for _, profile := range profiles {
		var conditions []Condition
		for _, omission := range profile.Omissions {
			conditions = append(conditions, omission.When...)
		}
		for _, metric := range profile.Metrics {
			if metric.OnlyWhen != nil {
				conditions = append(conditions, *metric.OnlyWhen)
			}
		}
		if len(conditions) == 0 {
			t.Errorf("%s has no rules", profile.Name)
		}
		for _, condition := range conditions {
			if !coveredByBlocks(profile, condition.Register) {
				t.Errorf("%s decides on 0x%04X but never reads it", profile.Name, condition.Register)
			}
		}
	}
}
