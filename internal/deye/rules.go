package deye

import (
	"slices"
	"strings"
)

// Condition holds when the masked register has one of the values. A zero Mask means all bits.
// A register that is not in the snapshot never satisfies a condition: without the setting there
// is no evidence, and a missing register would otherwise read as 0.
type Condition struct {
	Register uint16
	Mask     uint16
	Values   []uint16
}

func (c Condition) holds(registers map[int]uint16) bool {
	value, ok := registers[int(c.Register)]
	if !ok {
		return false
	}
	return slices.Contains(c.Values, masked(value, c.Mask))
}

func masked(value, mask uint16) uint16 {
	if mask == 0 {
		return value
	}
	return value & mask
}

// Omission leaves out the metrics it covers while all its conditions hold, because the inverter
// itself says they do not apply. A measurement that reads zero is never enough for one; it can
// only be asked for in addition to a setting, where a value that is not zero would disprove it.
type Omission struct {
	// Reason says why the metrics do not apply.
	Reason string
	When   []Condition
	Covers func(Metric) bool
}

func (o Omission) holds(registers map[int]uint16) bool {
	for _, condition := range o.When {
		if !condition.holds(registers) {
			return false
		}
	}
	return true
}

func coversNames(names ...string) func(Metric) bool {
	return func(metric Metric) bool { return slices.Contains(names, metric.Name) }
}

func coversPrefixes(prefixes ...string) func(Metric) bool {
	return func(metric Metric) bool {
		return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(metric.Name, prefix) })
	}
}

func coversLabel(key, value string) func(Metric) bool {
	return func(metric Metric) bool { return metric.Labels[key] == value }
}

// ActiveOmissions gives the reasons why metrics are left out of this snapshot.
func (p Profile) ActiveOmissions(registers map[int]uint16) []string {
	var reasons []string
	for _, omission := range p.Omissions {
		if omission.holds(registers) {
			reasons = append(reasons, omission.Reason)
		}
	}
	return reasons
}

// applicable returns the metrics that apply to the inverter this snapshot came from.
func (p Profile) applicable(registers map[int]uint16) []Metric {
	var active []Omission
	for _, omission := range p.Omissions {
		if omission.holds(registers) {
			active = append(active, omission)
		}
	}
	metrics := make([]Metric, 0, len(p.Metrics))
	for _, metric := range p.Metrics {
		if metric.OnlyWhen != nil && !metric.OnlyWhen.holds(registers) {
			continue
		}
		if slices.ContainsFunc(active, func(omission Omission) bool { return omission.Covers(metric) }) {
			continue
		}
		metrics = append(metrics, metric)
	}
	return metrics
}

// The settings below have the same meaning in both families, at different addresses. Values come
// from Deye's documents V119 (single-phase) and V105.1 (three-phase). All verified units read
// generator (0) and percentage (1), so the other values rest on the documents alone.
const (
	singlePhaseGeneratorPortRegister  = 0x00EB
	threePhaseGeneratorPortRegister   = 0x0085
	singlePhaseBatteryControlRegister = 0x00D5
	threePhaseBatteryControlRegister  = 0x006F

	generatorPortSmartLoad = 1 // 0 generator, 2 micro-inverter
	batteryControlVoltage  = 0 // 1 percentage
	batteryControlNone     = 2
)

var (
	singlePhaseSmartLoad = Condition{Register: singlePhaseGeneratorPortRegister, Values: []uint16{generatorPortSmartLoad}}
	threePhaseSmartLoad  = Condition{Register: threePhaseGeneratorPortRegister, Values: []uint16{generatorPortSmartLoad}}
)

// familyOmissions lists what a unit of either family can say it does not have.
func familyOmissions(smartLoad Condition, batteryControlRegister uint16) []Omission {
	return []Omission{{
		Reason: "the generator port feeds a load, so its power is deye_smart_load_power",
		When:   []Condition{smartLoad},
		Covers: coversNames("deye_micro_inverter_power"),
	}, {
		Reason: "the battery is managed by voltage, so the inverter does not use its SOC limits",
		When:   []Condition{{Register: batteryControlRegister, Values: []uint16{batteryControlVoltage}}},
		Covers: coversNames("deye_battery_shutdown_soc", "deye_battery_restart_soc", "deye_battery_low_soc"),
	}, {
		Reason: "there is no battery",
		When:   []Condition{{Register: batteryControlRegister, Values: []uint16{batteryControlNone}}},
		Covers: coversPrefixes("deye_battery_", "deye_bms_", "deye_daily_battery_", "deye_total_battery_"),
	}}
}

var threePhaseOmissions = familyOmissions(threePhaseSmartLoad, threePhaseBatteryControlRegister)

var singlePhaseOmissions = append(familyOmissions(singlePhaseSmartLoad, singlePhaseBatteryControlRegister), Omission{
	// An undocumented grid type is not listed, so it keeps L2: a needless zero is better than a
	// hidden leg.
	Reason: "the installation has one live wire",
	When: []Condition{
		{Register: gridTypeRegister, Values: []uint16{0, 3}},
		// 0 is also what a unit reads that does not implement the register, so both voltages
		// between L2 and neutral, on the grid and on the inverter's output, must agree.
		{Register: 0x0097, Values: []uint16{0}},
		{Register: 0x009B, Values: []uint16{0}},
	},
	Covers: coversLabel("phase", "l2"),
}, Omission{
	// Seen on a 16 kW unit without a meter: with the setting on, warning W04 (meter
	// communication failure) appeared and the external sensor went from -1010 W to a constant 0.
	Reason: "the external sensor is read from a meter that does not answer",
	When: []Condition{
		{Register: externalMeterRegister, Mask: 0x0001, Values: []uint16{1}},
		{Register: 0x0065, Mask: 0x0008, Values: []uint16{0x0008}},
	},
	Covers: coversNames("deye_external_ct_power"),
})
