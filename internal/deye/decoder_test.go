package deye

import (
	"strings"
	"testing"
)

func TestDecodeRules(t *testing.T) {
	tests := []struct {
		name   string
		metric Metric
		regs   map[int]uint16
		want   float64
	}{
		{"unsigned16", Metric{Name: "u16", Rule: RuleUnsigned16, Registers: []uint16{1}, Scale: 0.1}, map[int]uint16{1: 123}, 12.3},
		{"signed16", Metric{Name: "s16", Rule: RuleSigned16, Registers: []uint16{1}, Scale: 1}, map[int]uint16{1: 0xFF9C}, -100},
		{"unsigned32", Metric{Name: "u32", Rule: RuleUnsigned32, Registers: []uint16{1, 2}, Scale: 1}, map[int]uint16{1: 2, 2: 1}, 65538},
		{"signed32", Metric{Name: "s32", Rule: RuleSigned32, Registers: []uint16{1, 2}, Scale: 1}, map[int]uint16{1: 0xFFFE, 2: 0xFFFF}, -2},
		{"bitwise-or", Metric{Name: "or", Rule: RuleBitwiseOR, Registers: []uint16{1, 2}, Scale: 1}, map[int]uint16{1: 1, 2: 4}, 5},
		{"offset", Metric{Name: "offset", Rule: RuleUnsigned16, Registers: []uint16{1}, Scale: 0.1, Offset: 1000}, map[int]uint16{1: 1250}, 25},
		{"mask", Metric{Name: "mask", Rule: RuleUnsigned16, Registers: []uint16{1}, Scale: 1, Mask: 1}, map[int]uint16{1: 3}, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Decode(test.metric, test.regs)
			if err != nil {
				t.Fatalf("Decode() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("Decode() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestDecodeRejectsMissingRegister(t *testing.T) {
	_, err := Decode(Metric{Name: "missing", Rule: RuleUnsigned16, Registers: []uint16{0x42}, Scale: 1}, map[int]uint16{})
	if err == nil || !strings.Contains(err.Error(), "missing register 0x0042") {
		t.Fatalf("Decode() error = %v", err)
	}
}
