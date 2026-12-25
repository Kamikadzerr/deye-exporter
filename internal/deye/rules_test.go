package deye

import "testing"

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
