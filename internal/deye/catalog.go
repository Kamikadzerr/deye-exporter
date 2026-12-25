package deye

import (
	"sort"
	"strings"
)

type Rule uint8

const (
	RuleUnsigned16 Rule = 1
	RuleSigned16   Rule = 2
	RuleUnsigned32 Rule = 3
	RuleSigned32   Rule = 4
	RuleBitwiseOR  Rule = 6
	RuleTime       Rule = 9
)

type Aggregation uint8

const (
	Average Aggregation = iota
	Latest
)

type Metric struct {
	Name string
	Help string
	Unit string
	// Labels distinguishes series that share a name, so a quantity measured per phase or
	// per PV string is one metric with a label rather than several near-identical names.
	// Every metric sharing a Name must declare the same label keys.
	Labels      map[string]string
	Registers   []uint16
	Rule        Rule
	Scale       float64
	Offset      float64
	Mask        uint64
	Aggregation Aggregation
	// OnlyWhen publishes the metric only while the condition holds; nil means always.
	OnlyWhen *Condition
}

// labelled returns a copy carrying one label. Chainable for the rare multi-label metric.
func (m Metric) labelled(key, value string) Metric {
	labels := make(map[string]string, len(m.Labels)+1)
	for existing, current := range m.Labels {
		labels[existing] = current
	}
	labels[key] = value
	m.Labels = labels
	return m
}

// LabelKeys returns the metric's label names in a stable order.
func (m Metric) LabelKeys() []string {
	keys := make([]string, 0, len(m.Labels))
	for key := range m.Labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// LabelValues returns label values ordered to match LabelKeys.
func (m Metric) LabelValues() []string {
	keys := m.LabelKeys()
	values := make([]string, len(keys))
	for index, key := range keys {
		values[index] = m.Labels[key]
	}
	return values
}

// SeriesKey uniquely identifies the published series. Metric names alone no longer do,
// now that several metrics can share a name and differ only by label.
func (m Metric) SeriesKey() string {
	if len(m.Labels) == 0 {
		return m.Name
	}
	return m.Name + "\x00" + strings.Join(m.LabelValues(), "\x00")
}

func avg(name, help, unit string, rule Rule, scale, offset float64, registers ...uint16) Metric {
	return Metric{Name: name, Help: help, Unit: unit, Rule: rule, Scale: scale, Offset: offset, Registers: registers, Aggregation: Average}
}

func latest(name, help, unit string, rule Rule, scale, offset float64, registers ...uint16) Metric {
	return Metric{Name: name, Help: help, Unit: unit, Rule: rule, Scale: scale, Offset: offset, Registers: registers, Aggregation: Latest}
}

// lowByteLatest reads a setting from the low byte of a register whose high byte newer firmware
// uses for something else.
func lowByteLatest(name, help, unit string, register uint16) Metric {
	return Metric{Name: name, Help: help, Unit: unit, Rule: RuleUnsigned16, Scale: 1, Registers: []uint16{register}, Mask: 0x00FF, Aggregation: Latest}
}

// bitLatest reads one bit as 0 or 1.
func bitLatest(name, help string, register uint16, bit uint) Metric {
	return Metric{Name: name, Help: help, Rule: RuleUnsigned16, Scale: 1 / float64(uint16(1)<<bit), Registers: []uint16{register}, Mask: 1 << bit, Aggregation: Latest}
}

// onlyWhen returns a copy that is published only while the condition holds.
func (m Metric) onlyWhen(condition Condition) Metric {
	m.OnlyWhen = &condition
	return m
}

func maskedLatest(name, help string, register uint16) Metric {
	return Metric{Name: name, Help: help, Rule: RuleUnsigned16, Scale: 1, Registers: []uint16{register}, Mask: 1, Aggregation: Latest}
}

// The single-phase family keeps its rated power at 0x0010 (low word) and 0x0011 (high
// word) in 0.1 W, not at the three-phase 0x0014/0x0015. Verified on an 8 kW SG04LP1
// (0x3880, 0x0001) and a 16 kW unit (0x7100, 0x0002).
const (
	singlePhaseRatedPowerLowReg  = 0x0010
	singlePhaseRatedPowerHighReg = 0x0011
	// singlePhaseLargeRatingW splits the two single-phase profiles, following Deye's one
	// manual for the 12, 14 and 16 kW SG01LP1 units. Units at or above it are taken to report
	// grid, CT and load power in 10 W and battery current in 0.1 A (see SinglePhase12To16K),
	// but only when they do not state the unit themselves in acPowerUnitRegister.
	singlePhaseLargeRatingW = 12000
	// acPowerUnitRegister holds the step of the AC power registers in W, 1 or 10 (register 54
	// "AC power ratio" in Deye's single-phase document V119). It reads 1 on the 8 kW unit and
	// 10 on the 16 kW one. Some units leave it at 0.
	acPowerUnitRegister = 0x0036

	// gridTypeRegister holds the Grid Type setting (register 286 in Deye's single-phase document
	// V119): 0 single-phase, 1 split-phase 120/240 V, 2 two legs of three-phase 120/208 V,
	// 3 single-phase 120 V. It reads 0 on the 8 kW and the 16 kW unit, both on 230 V, where
	// every L2 register has only ever read 0. The other values rest on the document alone.
	gridTypeRegister = 0x011E

	// externalMeterRegister holds the Ex_MeterCT setting in bit 0 (register 326 in V119).
	externalMeterRegister = 0x0146
)

// singlePhaseUnitScales follows the unit the inverter states, because neither the rating nor
// the model settles it: a 10 kW SG02LP1 reports 10 W steps (esphome-deye-inverter#123, #127),
// and a 12 kW SG01LP1 went from 1 W to 10 W in a firmware update (ha-solarman#298).
//
// Battery current is not in Deye's list, but its step moves with the unit on every model
// reported so far: 0.01 A at 1 W, 0.1 A at 10 W (esphome-deye-inverter#127, #158, #167). The
// exception is the firmware rule on SinglePhase12To16K. Battery power is in Deye's list, but
// stays in 1 W on the 16 kW unit and on that 10 kW one, so it is left alone here.
var singlePhaseUnitScales = map[uint16]map[uint16]float64{
	1: {
		0x00A7: 1, 0x00A8: 1, 0x00A9: 1, // internal CT and total grid power
		0x00AA: 1, 0x00AB: 1, // external CT power
		0x00B0: 1, 0x00B1: 1, 0x00B2: 1, // load power
		0x00BF: 0.01, // battery current
	},
	10: singlePhase12To16KScales,
}

// SinglePhase is the low-voltage single-phase hybrid map used by the SUN-*-SG04LP1
// family. It is the historical default, and the fallback when a single-phase unit's
// rating cannot be read.
var SinglePhase = Profile{
	Name:        "single-phase",
	Description: "low-voltage single-phase hybrid below 12 kW (SUN-*-SG04LP1 family)",
	DeviceTypes: []uint16{0x0003, 0x0300},
	// Registers 0x000B-0x0017 answer on this hardware but do not carry the phase / MPPT /
	// firmware layout the three-phase family uses: 0x0016 reads 0x1A08 here, which would
	// decode as 8 phases and 10 MPPTs. Verified against a live SG04LP1. Only the rating,
	// which this family keeps at 0x0010/0x0011, is read.
	ExtendedIdentity:    false,
	RatedPowerRegisters: []int{singlePhaseRatedPowerLowReg, singlePhaseRatedPowerHighReg},
	FirmwareRegisters:   singlePhaseFirmwareRegisters,
	UnitScales:          singlePhaseUnitScales,
	Omissions:           singlePhaseOmissions,
	Settings:            singlePhaseSettings,
	SettingsArea:        singlePhaseSettingsArea,
	LiveInSettings:      singlePhaseLiveInSettings,
	MaxRatedPowerW:      singlePhaseLargeRatingW,
	Metrics:             singlePhaseMetrics,
	RegisterBlocks: [][2]int{
		{0x0036, 0x0070}, // from acPowerUnitRegister
		{0x0096, 0x00F9},
		{0x00FA, 0x011E}, // to gridTypeRegister
		{0x0138, 0x0146}, // to externalMeterRegister
	},
	OptionalRegisters: [][2]int{
		{0x0036, 0x003E}, // acPowerUnitRegister
		{0x0118, 0x011E}, // gridTypeRegister
		{0x0144, 0x0146}, // externalMeterRegister
	},
}

const (
	smartLoadHelp     = "Power delivered to the smart load on the generator port; published instead of deye_micro_inverter_power while the port is set to that use"
	gridConnectedHelp = "Whether the inverter's grid relay is closed; 0 while the grid is present but not connected, too"
)

var singlePhaseMetrics = []Metric{
	// Solar.
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 1, 0, 0x00BA).labelled("string", "1"),
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 1, 0, 0x00BB).labelled("string", "2"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x006D).labelled("string", "1"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x006F).labelled("string", "2"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x006E).labelled("string", "1"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x0070).labelled("string", "2"),
	latest("deye_daily_production", "Solar energy produced today", "kWh", RuleUnsigned16, 0.1, 0, 0x006C),
	latest("deye_total_production", "Total lifetime solar energy produced", "kWh", RuleUnsigned32, 0.1, 0, 0x0060, 0x0061),
	avg("deye_micro_inverter_power", "Micro-inverter or generator input power", "W", RuleUnsigned16, 1, 0, 0x00A6),
	avg("deye_smart_load_power", smartLoadHelp, "W", RuleUnsigned16, 1, 0, 0x00A6).onlyWhen(singlePhaseSmartLoad),

	// Battery.
	avg("deye_battery_voltage", "Battery pack voltage", "V", RuleUnsigned16, 0.01, 0, 0x00B7),
	avg("deye_battery_current", "Battery current; negative means charging", "A", RuleSigned16, 0.01, 0, 0x00BF),
	avg("deye_battery_power", "Battery power; negative means charging", "W", RuleSigned16, 1, 0, 0x00BE),
	avg("deye_battery_soc", "Battery state of charge", "%", RuleUnsigned16, 1, 0, 0x00B8),
	avg("deye_battery_temperature", "Battery temperature", "degrees Celsius", RuleUnsigned16, 0.1, 1000, 0x00B6),
	latest("deye_battery_capacity_ah", "Effective battery capacity reported by the inverter", "Ah", RuleUnsigned16, 1, 0, 0x00CC),
	latest("deye_battery_configured_capacity_ah", "Battery capacity configured in the inverter", "Ah", RuleUnsigned16, 1, 0, 0x00CC),
	latest("deye_battery_max_charge_current", "Maximum battery charge current configured in the inverter", "A", RuleUnsigned16, 1, 0, 0x00D2),
	latest("deye_battery_max_discharge_current", "Maximum battery discharge current configured in the inverter", "A", RuleUnsigned16, 1, 0, 0x00D3),
	latest("deye_battery_shutdown_soc", "Battery SOC at which off-grid inverter output shuts down", "%", RuleUnsigned16, 1, 0, 0x00D9),
	latest("deye_battery_restart_soc", "Battery SOC at which inverter output restarts after shutdown", "%", RuleUnsigned16, 1, 0, 0x00DA),
	latest("deye_battery_low_soc", "Low-battery SOC used by on-grid reserve behavior", "%", RuleUnsigned16, 1, 0, 0x00DB),
	latest("deye_bms_charge_voltage_limit", "Battery charge voltage limit currently reported by the BMS", "V", RuleUnsigned16, 0.01, 0, 0x0138),
	latest("deye_bms_discharge_voltage_limit", "Battery discharge voltage limit currently reported by the BMS; zero means unavailable", "V", RuleUnsigned16, 0.01, 0, 0x0139),
	latest("deye_bms_allowed_charge_current", "Battery charge current currently allowed by the BMS", "A", RuleUnsigned16, 1, 0, 0x013A),
	latest("deye_bms_allowed_discharge_current", "Battery discharge current currently allowed by the BMS", "A", RuleUnsigned16, 1, 0, 0x013B),
	latest("deye_daily_battery_charge", "Energy charged into battery today", "kWh", RuleUnsigned16, 0.1, 0, 0x0046),
	latest("deye_daily_battery_discharge", "Energy discharged from battery today", "kWh", RuleUnsigned16, 0.1, 0, 0x0047),
	latest("deye_total_battery_charge", "Total lifetime energy charged into battery", "kWh", RuleUnsigned32, 0.1, 0, 0x0048, 0x0049),
	latest("deye_total_battery_discharge", "Total lifetime energy discharged from battery", "kWh", RuleUnsigned32, 0.1, 0, 0x004A, 0x004B),

	// Grid.
	avg("deye_total_grid_power", "Net grid power; positive means importing", "W", RuleSigned16, 1, 0, 0x00A9),
	avg("deye_grid_voltage", "Grid voltage", "V", RuleUnsigned16, 0.1, 0, 0x0096).labelled("phase", "l1"),
	avg("deye_grid_voltage", "Grid voltage", "V", RuleUnsigned16, 0.1, 0, 0x0097).labelled("phase", "l2"),
	avg("deye_grid_current", "Grid current", "A", RuleUnsigned16, 0.01, 0, 0x00A0).labelled("phase", "l1"),
	avg("deye_grid_current", "Grid current", "A", RuleUnsigned16, 0.01, 0, 0x00A1).labelled("phase", "l2"),
	avg("deye_internal_ct_power", "Internal CT sensor power", "W", RuleSigned16, 1, 0, 0x00A7).labelled("phase", "l1"),
	avg("deye_internal_ct_power", "Internal CT sensor power", "W", RuleSigned16, 1, 0, 0x00A8).labelled("phase", "l2"),
	avg("deye_external_ct_power", "External CT sensor power", "W", RuleSigned16, 1, 0, 0x00AA).labelled("phase", "l1"),
	avg("deye_external_ct_power", "External CT sensor power", "W", RuleSigned16, 1, 0, 0x00AB).labelled("phase", "l2"),
	latest("deye_daily_energy_bought", "Energy imported from grid today", "kWh", RuleUnsigned16, 0.1, 0, 0x004C),
	latest("deye_daily_energy_sold", "Energy exported to grid today", "kWh", RuleUnsigned16, 0.1, 0, 0x004D),
	// The high word sits at 0x0050, not 0x004F: the Deye map wedges grid frequency
	// between the two halves of this counter, so the pair is deliberately not contiguous.
	latest("deye_total_energy_bought", "Total lifetime energy imported from grid", "kWh", RuleUnsigned32, 0.1, 0, 0x004E, 0x0050),
	latest("deye_total_energy_sold", "Total lifetime energy exported to grid", "kWh", RuleUnsigned32, 0.1, 0, 0x0051, 0x0052),
	bitLatest("deye_grid_connected", gridConnectedHelp, 0x00C2, 0),
	// Named after the community map, but this is the inverter's signed net AC energy, not
	// grid export (that is deye_total_energy_sold). See the pin in catalog_test.go.
	latest("deye_total_grid_production", "Inverter net lifetime AC energy, delivered minus drawn; negative when charging from the grid outweighs output", "kWh", RuleSigned32, 0.1, 0, 0x003F, 0x0040),

	// Load.
	avg("deye_total_load_power", "Total house load power", "W", RuleUnsigned16, 1, 0, 0x00B2),
	avg("deye_load_power", "House load power", "W", RuleUnsigned16, 1, 0, 0x00B0).labelled("phase", "l1"),
	avg("deye_load_power", "House load power", "W", RuleUnsigned16, 1, 0, 0x00B1).labelled("phase", "l2"),
	// One register covers the whole output on a split-phase unit rather than a single
	// phase, so it is labelled "combined" instead of being attributed to L1.
	avg("deye_load_voltage", "Load output voltage", "V", RuleUnsigned16, 0.1, 0, 0x009D).labelled("phase", "combined"),
	latest("deye_daily_load_consumption", "Load energy consumed today", "kWh", RuleUnsigned16, 0.1, 0, 0x0054),
	latest("deye_total_load_consumption", "Total lifetime load energy consumed", "kWh", RuleUnsigned32, 0.1, 0, 0x0055, 0x0056),

	// Inverter.
	avg("deye_total_power", "Total inverter output power", "W", RuleSigned16, 1, 0, 0x00AF),
	avg("deye_grid_frequency", "Grid frequency", "Hz", RuleUnsigned16, 0.01, 0, 0x004F),
	avg("deye_load_frequency", "Load output frequency", "Hz", RuleUnsigned16, 0.01, 0, 0x00C0),
	avg("deye_current", "Inverter output current", "A", RuleSigned16, 0.01, 0, 0x00A4).labelled("phase", "l1"),
	avg("deye_current", "Inverter output current", "A", RuleSigned16, 0.01, 0, 0x00A5).labelled("phase", "l2"),
	avg("deye_inverter_power", "Inverter output power", "W", RuleSigned16, 1, 0, 0x00AD).labelled("phase", "l1"),
	avg("deye_inverter_power", "Inverter output power", "W", RuleSigned16, 1, 0, 0x00AE).labelled("phase", "l2"),
	avg("deye_dc_temperature", "DC side heatsink temperature", "degrees Celsius", RuleSigned16, 0.1, 1000, 0x005A),
	avg("deye_ac_temperature", "AC side inverter heatsink temperature", "degrees Celsius", RuleSigned16, 0.1, 1000, 0x005B),

	// Folds six fault registers into one 16-bit mask, so a set bit says something is
	// wrong but not which register raised it: bit 3 of 0x0065 and bit 3 of 0x006A are
	// indistinguishable here. Kept for parity with the upstream catalog.
	latest("deye_alert", "Inverter fault and alert bitmask", "", RuleBitwiseOR, 1, 0, 0x0065, 0x0066, 0x0067, 0x0068, 0x0069, 0x006A),

	// Time of use.
	maskedLatest("deye_time_of_use", "Time-of-use master enable", 0x00F8),
	latest("deye_time_of_use_time_1", "Time-of-use slot 1 end time in HHMM", "", RuleTime, 1, 0, 0x00FA),
	latest("deye_time_of_use_time_2", "Time-of-use slot 2 end time in HHMM", "", RuleTime, 1, 0, 0x00FB),
	latest("deye_time_of_use_time_3", "Time-of-use slot 3 end time in HHMM", "", RuleTime, 1, 0, 0x00FC),
	latest("deye_time_of_use_time_4", "Time-of-use slot 4 end time in HHMM", "", RuleTime, 1, 0, 0x00FD),
	latest("deye_time_of_use_time_5", "Time-of-use slot 5 end time in HHMM", "", RuleTime, 1, 0, 0x00FE),
	latest("deye_time_of_use_time_6", "Time-of-use slot 6 end time in HHMM", "", RuleTime, 1, 0, 0x00FF),
	latest("deye_time_of_use_power_1", "Time-of-use slot 1 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0100),
	latest("deye_time_of_use_power_2", "Time-of-use slot 2 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0101),
	latest("deye_time_of_use_power_3", "Time-of-use slot 3 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0102),
	latest("deye_time_of_use_power_4", "Time-of-use slot 4 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0103),
	latest("deye_time_of_use_power_5", "Time-of-use slot 5 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0104),
	latest("deye_time_of_use_power_6", "Time-of-use slot 6 charge power limit", "%", RuleUnsigned16, 1, 0, 0x0105),
	lowByteLatest("deye_time_of_use_soc_1", "Time-of-use slot 1 minimum SOC", "%", 0x010C),
	lowByteLatest("deye_time_of_use_soc_2", "Time-of-use slot 2 minimum SOC", "%", 0x010D),
	lowByteLatest("deye_time_of_use_soc_3", "Time-of-use slot 3 minimum SOC", "%", 0x010E),
	lowByteLatest("deye_time_of_use_soc_4", "Time-of-use slot 4 minimum SOC", "%", 0x010F),
	lowByteLatest("deye_time_of_use_soc_5", "Time-of-use slot 5 minimum SOC", "%", 0x0110),
	lowByteLatest("deye_time_of_use_soc_6", "Time-of-use slot 6 minimum SOC", "%", 0x0111),
	maskedLatest("deye_time_of_use_enable_1", "Time-of-use slot 1 enabled", 0x0112),
	maskedLatest("deye_time_of_use_enable_2", "Time-of-use slot 2 enabled", 0x0113),
	maskedLatest("deye_time_of_use_enable_3", "Time-of-use slot 3 enabled", 0x0114),
	maskedLatest("deye_time_of_use_enable_4", "Time-of-use slot 4 enabled", 0x0115),
	maskedLatest("deye_time_of_use_enable_5", "Time-of-use slot 5 enabled", 0x0116),
	maskedLatest("deye_time_of_use_enable_6", "Time-of-use slot 6 enabled", 0x0117),
}
