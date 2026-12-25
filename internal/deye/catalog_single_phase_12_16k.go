package deye

import "slices"

// SinglePhase12To16K is the low-voltage single-phase hybrid map for units rated 12 kW and
// above (the SUN-12/14/16K-SG01LP1 class). These units report the same device type as the
// SG04LP1, so register 0x0000 cannot tell them apart; their rating at 0x0010/0x0011 can.
//
// The register map is the SG04LP1 one with nine registers scaled differently and one
// metric left out. Read through the SG04LP1 map, grid, CT and load power come out ten
// times too small and battery current ten times too small, while every value still looks
// plausible.
//
// Firmware checked: the scales and the omission below hold on one 16 kW unit. On
// 2026-12-03 its identity registers read 0x0002 = 0x0201, 0x0009 = 0x8102,
// 0x000B = 0x1727, 0x000D = 0x9028 and 0x000E = 0xC382, and that day's samples satisfied
// every V*I relation listed on singlePhase12To16KScales. Community maps read 0x0002 as the
// protocol version, 0x000B and 0x000D as the control board firmware, and 0x000E as the
// comm board firmware. Deye Cloud lists the unit's DSP version as 1514. Deye has changed scales between releases without notice:
// on a SUN-16K, battery current went from 0.01 A to 0.1 A when the control board moved
// from 0x9022 to 0x9027 (see singlePhase12To16KFirmwareScales). After a firmware
// update, recheck the scales with V*I against power before trusting the values.
var SinglePhase12To16K = Profile{
	Name:                "single-phase-12-16k",
	Description:         "low-voltage single-phase hybrid rated 12 kW and above (SUN-12/14/16K-SG01LP1 class)",
	DeviceTypes:         []uint16{0x0003, 0x0300},
	ExtendedIdentity:    false,
	RatedPowerRegisters: []int{singlePhaseRatedPowerLowReg, singlePhaseRatedPowerHighReg},
	FirmwareRegisters:   singlePhaseFirmwareRegisters,
	FirmwareScales:      singlePhase12To16KFirmwareScales,
	UnitScales:          singlePhaseUnitScales,
	Omissions:           singlePhaseOmissions,
	Settings:            singlePhaseSettings,
	SettingsArea:        singlePhaseSettingsArea,
	LiveInSettings:      singlePhaseLiveInSettings,
	MinRatedPowerW:      singlePhaseLargeRatingW,
	Metrics: withoutMetrics(
		rescaledMetrics(singlePhaseMetrics, singlePhase12To16KScales),
		singlePhase12To16KOmitted,
	),
	RegisterBlocks:    SinglePhase.RegisterBlocks,
	OptionalRegisters: SinglePhase.OptionalRegisters,
}

// singlePhase12To16KFirmwareScales covers battery current on a 16 kW SG01LP1, which went from
// 0.01 A to 0.1 A when its control board moved from 0x9022 to 0x9027 (StephanJoubert/
// home_assistant_solarman#651). 0x9023 to 0x9026 are unverified and get the older scale. The
// first digit stands for the model, not the release (0x3... on 5 kW units, 0x6... on 8 kW,
// 0xB... on the SG02LP1), so the rule stops at this model's own versions.
var singlePhase12To16KFirmwareScales = []FirmwareScale{{
	Component:     "control_board",
	MinVersion:    0x9000,
	BeforeVersion: 0x9027,
	Scales:        map[uint16]float64{0x00BF: 0.01},
}}

// singlePhase12To16KScales lists every register whose scale differs from the SG04LP1 map
// on these units. They apply to any single-phase unit that reports 10 W steps, and to units
// of this size that do not report the step (see singlePhaseUnitScales). Each was verified on a live 16 kW unit, on the firmware listed on
// SinglePhase12To16K, against Deye Cloud and against relations that hold whatever the map
// says: grid V*I equals grid power, grid minus load equals the inverter's own draw, the
// external CT mirrors the grid, and battery V*I equals battery power. The L2 registers
// read 0 on that unit and follow their L1 counterparts.
//
// Unverified: PV power, voltage and current (0x00BA, 0x00BB, 0x006D-0x0070), because the
// verified unit has no PV connected. They keep the SG04LP1 scale until a unit with panels
// shows otherwise. Checked against Deye Cloud and found identical to the SG04LP1 scale:
// inverter power (0x00AD-0x00AF), battery power (0x00BE), battery voltage, SOC and
// temperature, grid and inverter current, grid and load voltage, frequencies, AC heatsink
// temperature, battery capacity and BMS current limits, the lifetime and daily energy
// counters, and the micro-inverter input (0x00A6).
var singlePhase12To16KScales = map[uint16]float64{
	0x00A7: 10,  // internal CT power L1
	0x00A8: 10,  // internal CT power L2
	0x00A9: 10,  // total grid power
	0x00AA: 10,  // external CT power L1
	0x00AB: 10,  // external CT power L2
	0x00B0: 10,  // load power L1
	0x00B1: 10,  // load power L2
	0x00B2: 10,  // total load power
	0x00BF: 0.1, // battery current
}

// singlePhase12To16KOmitted names the SG04LP1 metrics these units do not report. The
// register is still read, because its block also holds live values; only the metric is
// not published.
//
// deye_dc_temperature (0x005A) reads a constant raw 495, which decodes to -50.5 degrees C,
// on the verified unit. It held that value for days, and Deye Cloud shows the same.
// A scan of 0x0000-0x031F, sampled for 40 minutes while the AC heatsink (0x005B) moved
// between 45 and 48 degrees C, found no other register carrying a DC-side temperature.
// Deye's 12-16K manual says the LCD's DC-T reading is "not available for some LCD FW", and
// another SUN-16K owner reports -41 degrees C for it (home_assistant_solarman#651).
//
// TODO: recheck 0x005A on firmware newer than the one listed on SinglePhase12To16K, and
// publish deye_dc_temperature again if it tracks the heatsink.
var singlePhase12To16KOmitted = []string{"deye_dc_temperature"}

// rescaledMetrics copies a catalog, replacing the scale of each metric whose first register
// appears in scales. Everything else is shared verbatim, so catalogs derived from one
// another cannot drift apart.
func rescaledMetrics(metrics []Metric, scales map[uint16]float64) []Metric {
	rescaled := make([]Metric, len(metrics))
	for index, metric := range metrics {
		if scale, ok := scales[metric.Registers[0]]; ok {
			metric.Scale = scale
		}
		rescaled[index] = metric
	}
	return rescaled
}

// withoutMetrics copies a catalog, leaving out every series of each named metric.
func withoutMetrics(metrics []Metric, names []string) []Metric {
	kept := make([]Metric, 0, len(metrics))
	for _, metric := range metrics {
		if !slices.Contains(names, metric.Name) {
			kept = append(kept, metric)
		}
	}
	return kept
}
