package deye

import (
	"context"
	"fmt"
	"strconv"
)

// Setting is an inverter setting published by name.
type Setting struct {
	Name     string
	Register uint16
	Mask     uint16 // zero means all bits
	Values   map[uint16]string
}

func (s Setting) text(raw uint16) string {
	value := masked(raw, s.Mask)
	if name, ok := s.Values[value]; ok {
		return name
	}
	return strconv.Itoa(int(value))
}

// SettingValues names the settings found in a snapshot. A value without a name is given as its
// number, and a register that was not read has no entry.
func (p Profile) SettingValues(registers map[int]uint16) map[string]string {
	values := make(map[string]string, len(p.Settings))
	for _, setting := range p.Settings {
		if raw, ok := registers[int(setting.Register)]; ok {
			values[setting.Name] = setting.text(raw)
		}
	}
	return values
}

// SettingName returns the name of the setting kept in a register, or "" when none is known.
func (p Profile) SettingName(register int) string {
	for _, setting := range p.Settings {
		if int(setting.Register) == register {
			return setting.Name
		}
	}
	return ""
}

// WatchedRegisters lists the settings area without its measurements, in order.
func (p Profile) WatchedRegisters() []int {
	var registers []int
	for _, block := range blocksWithout(p.SettingsArea, p.LiveInSettings) {
		for address := block[0]; address <= block[1]; address++ {
			registers = append(registers, address)
		}
	}
	return registers
}

// SettingsBlocks cuts the settings area into parts of one request each.
func (p Profile) SettingsBlocks() [][2]int {
	var blocks [][2]int
	for _, area := range p.SettingsArea {
		for start := area[0]; start <= area[1]; start += maxRegistersPerRequest {
			blocks = append(blocks, [2]int{start, min(start+maxRegistersPerRequest-1, area[1])})
		}
	}
	return blocks
}

// Settings reads one block of the settings area over the poller's own connection. It makes a
// single attempt, because nothing the exporter measures depends on it. A failure closes the
// connection, so a late reply cannot be taken as the answer to the next poll.
func (c *SnapshotClient) Settings(ctx context.Context, block [2]int) (map[int]uint16, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	registers, err := c.readAll([][2]int{block})
	if err != nil {
		_ = c.reader.Close()
		return nil, fmt.Errorf("read settings block: %w", err)
	}
	return registers, nil
}

// The areas follow Deye's documents, which keep the settings together. The live ranges are the
// battery values the catalogs already publish and, on three-phase units, the clock.
//
// In eight readings of a 16 kW unit over one evening, only live battery values and one setting
// that was changed on purpose differed. The three-phase ranges rest on two readings of a 30 kW
// unit, 25 seconds apart; add a register that turns out to be live to the list.
var (
	singlePhaseSettingsArea   = [][2]int{{0x00C8, 0x015E}}
	singlePhaseLiveInSettings = [][2]int{{0x0138, 0x0143}}
	threePhaseSettingsArea    = [][2]int{{0x003C, 0x01C1}}
	threePhaseLiveInSettings  = [][2]int{{0x003E, 0x0040}, {0x00D2, 0x00DF}}
)

// The names are label values that dashboards and stored history rely on: add to them, but do not
// change them. Meanings come from Deye's documents V119 (single-phase) and V105.1 (three-phase).
var (
	switchValues      = map[uint16]string{0: "off", 1: "on"}
	batteryTypeValues = map[uint16]string{0: "lead_acid", 1: "lithium"}
	batteryControl    = map[uint16]string{batteryControlVoltage: "voltage", 1: "percentage", batteryControlNone: "no_battery"}
	generatorPort     = map[uint16]string{0: "generator", generatorPortSmartLoad: "smart_load", 2: "micro_inverter"}
	workModeValues    = map[uint16]string{0: "selling_first", 1: "zero_export_to_load", 2: "zero_export_to_ct"}
)

var singlePhaseSettings = []Setting{
	{Name: "grid_type", Register: gridTypeRegister, Values: map[uint16]string{0: "single_phase", 1: "split_phase", 2: "three_phase_120_208", 3: "single_phase_120"}},
	{Name: "power_step", Register: acPowerUnitRegister, Values: map[uint16]string{1: "1w", 10: "10w"}},
	{Name: "battery_type", Register: 0x00C8, Values: batteryTypeValues},
	{Name: "battery_control", Register: singlePhaseBatteryControlRegister, Values: batteryControl},
	{Name: "generator_port", Register: singlePhaseGeneratorPortRegister, Values: generatorPort},
	{Name: "work_mode", Register: 0x00F4, Values: workModeValues},
	{Name: "solar_sell", Register: 0x00F7, Values: switchValues},
	{Name: "time_of_use", Register: 0x00F8, Mask: 0x0001, Values: switchValues},
	{Name: "external_meter", Register: externalMeterRegister, Mask: 0x0001, Values: switchValues},
}

var threePhaseSettings = []Setting{
	{Name: "battery_type", Register: 0x0062, Values: batteryTypeValues},
	{Name: "battery_control", Register: threePhaseBatteryControlRegister, Values: batteryControl},
	{Name: "generator_port", Register: threePhaseGeneratorPortRegister, Values: generatorPort},
	{Name: "work_mode", Register: 0x008E, Values: workModeValues},
	{Name: "solar_sell", Register: 0x0091, Values: switchValues},
	{Name: "time_of_use", Register: 0x0092, Mask: 0x0001, Values: switchValues},
}
