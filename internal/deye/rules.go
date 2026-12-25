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
// itself says they do not apply. Never base one on a measurement that reads zero.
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

// singlePhaseOmissions lists what a single-phase unit can say it does not have.
var singlePhaseOmissions = []Omission{{
	// An undocumented grid type is not listed, so it keeps L2: a needless zero is better than a
	// hidden leg.
	Reason: "the installation has one live wire",
	When:   []Condition{{Register: gridTypeRegister, Values: []uint16{0, 3}}},
	Covers: coversLabel("phase", "l2"),
}}
