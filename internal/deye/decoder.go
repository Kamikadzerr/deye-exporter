package deye

import "fmt"

// DecodeAll decodes every metric of the profile. The unit register is part of the snapshot, so
// the scales it selects always belong to the values next to it. L2 is left out where the
// inverter says it has none.
func DecodeAll(profile Profile, registers map[int]uint16) (map[string]float64, error) {
	values := make(map[string]float64, len(profile.Metrics))
	unitScales := profile.UnitScales[registers[acPowerUnitRegister]]
	hideL2 := profile.hasNoL2(registers)
	for _, metric := range profile.Metrics {
		if hideL2 && metric.Labels["phase"] == "l2" {
			continue
		}
		if scale, ok := unitScales[metric.Registers[0]]; ok {
			metric.Scale = scale
		}
		value, err := Decode(metric, registers)
		if err != nil {
			return nil, err
		}
		values[metric.SeriesKey()] = value
	}
	return values, nil
}

func Decode(metric Metric, registers map[int]uint16) (float64, error) {
	rawRegisters := make([]uint16, len(metric.Registers))
	for index, address := range metric.Registers {
		value, ok := registers[int(address)]
		if !ok {
			return 0, fmt.Errorf("decode %s: missing register 0x%04X", metric.Name, address)
		}
		rawRegisters[index] = value
	}

	var value int64
	switch metric.Rule {
	case RuleUnsigned16, RuleTime:
		value = int64(rawRegisters[0])
	case RuleSigned16:
		value = int64(int16(rawRegisters[0]))
	case RuleUnsigned32:
		value = int64(uint32(rawRegisters[0]) | uint32(rawRegisters[1])<<16)
	case RuleSigned32:
		value = int64(int32(uint32(rawRegisters[0]) | uint32(rawRegisters[1])<<16))
	case RuleBitwiseOR:
		var combined uint16
		for _, register := range rawRegisters {
			combined |= register
		}
		value = int64(combined)
	default:
		return 0, fmt.Errorf("decode %s: unsupported rule %d", metric.Name, metric.Rule)
	}

	if metric.Mask != 0 {
		value = int64(uint64(value) & metric.Mask)
	}
	return (float64(value) - metric.Offset) * metric.Scale, nil
}
