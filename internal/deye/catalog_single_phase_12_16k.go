package deye

// SinglePhase12To16K is the low-voltage single-phase hybrid map for units rated 12 kW and
// above (the SUN-12/14/16K-SG01LP1 class). These units report the same device type as the
// SG04LP1, so register 0x0000 cannot tell them apart; their rating at 0x0010/0x0011 can.
//
// The register map is the SG04LP1 one with nine registers scaled differently. Read
// through the SG04LP1 map, grid, CT and load power come out ten times too small and
// battery current ten times too small, while every value still looks plausible.
var SinglePhase12To16K = Profile{
	Name:                "single-phase-12-16k",
	Description:         "low-voltage single-phase hybrid rated 12 kW and above (SUN-12/14/16K-SG01LP1 class)",
	DeviceTypes:         []uint16{0x0003, 0x0300},
	ExtendedIdentity:    false,
	RatedPowerRegisters: []int{singlePhaseRatedPowerLowReg, singlePhaseRatedPowerHighReg},
	MinRatedPowerW:      singlePhaseLargeRatingW,
	Metrics:             rescaledMetrics(singlePhaseMetrics, singlePhase12To16KScales),
	RegisterBlocks:      SinglePhase.RegisterBlocks,
}

// singlePhase12To16KScales lists every register whose scale differs from the SG04LP1 map
// on these units. Each was verified on a live 16 kW unit against Deye Cloud and against
// relations that hold whatever the map says: grid V*I equals grid power, grid minus load
// equals the inverter's own draw, the external CT mirrors the grid, and battery V*I equals
// battery power. The L2 registers read 0 on that unit and follow their L1 counterparts.
//
// Unverified: PV power, voltage and current (0x00BA, 0x00BB, 0x006D-0x0070), because the
// verified unit has no PV connected. They keep the SG04LP1 scale until a unit with panels
// shows otherwise. Checked against Deye Cloud and found identical to the SG04LP1 scale:
// inverter power (0x00AD-0x00AF), battery power (0x00BE), battery voltage, SOC and
// temperature, grid and inverter current, grid and load voltage, frequencies, AC and DC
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

// rescaledMetrics copies a catalog, replacing the scale of each single-register metric
// whose register appears in scales. Everything else is shared verbatim, so the two
// single-phase profiles cannot drift apart.
func rescaledMetrics(metrics []Metric, scales map[uint16]float64) []Metric {
	rescaled := make([]Metric, len(metrics))
	for index, metric := range metrics {
		if scale, ok := scales[metric.Registers[0]]; ok && len(metric.Registers) == 1 {
			metric.Scale = scale
		}
		rescaled[index] = metric
	}
	return rescaled
}
