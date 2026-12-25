package deye

import (
	"context"
	"fmt"
	"maps"
)

// The two families keep firmware versions in different identity registers. The same address
// means different things on each: 0x000D is the control board firmware on single-phase units
// and the auxiliary MCU on three-phase ones. Names follow Deye's Modbus documents, which
// split a board's firmware over a main version and numbered "fields"; on three-phase units
// field 2 of the control board is a factory-set hardware code, not a release number.
var (
	singlePhaseFirmwareRegisters = map[string]int{
		"control_board":           0x000D,
		"control_board_field2":    0x000C,
		"control_board_auxiliary": 0x000B,
		"comm_board":              0x000E,
		"comm_board_field2":       0x000A,
	}
	threePhaseFirmwareRegisters = map[string]int{
		"control_board":           0x000F,
		"control_board_field2":    0x000E,
		"control_board_auxiliary": 0x000B,
		"comm_board":              0x0012,
		"comm_board_field2":       0x0011,
		"auxiliary_mcu":           0x000D,
	}
)

// FirmwareVersions returns the raw firmware version of each component, keyed by component
// name. Components that read as unset are left out.
//
// An inverter restarts during a firmware update and can briefly answer with zeros or
// garbage, so a block without this profile's device type, without any version, or without
// one that FirmwareScales depends on is an error rather than a new version.
func (p Profile) FirmwareVersions(registers map[int]uint16) (map[string]uint16, error) {
	if deviceType := registers[deviceTypeRegister]; !p.Accepts(deviceType) {
		return nil, fmt.Errorf("read firmware versions: device type 0x%04X does not belong to profile %s", deviceType, p.Name)
	}
	versions := make(map[string]uint16, len(p.FirmwareRegisters))
	for component, address := range p.FirmwareRegisters {
		if raw := registers[address]; raw != 0 && raw != 0xFFFF {
			versions[component] = raw
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("read firmware versions: no version register is set")
	}
	for _, rule := range p.FirmwareScales {
		if _, ok := versions[rule.Component]; !ok {
			return nil, fmt.Errorf("read firmware versions: %s, which selects register scales, is not set", rule.Component)
		}
	}
	return versions, nil
}

// Identity rereads the identity block over the poller's own connection. It makes a single
// attempt, because nothing the exporter measures depends on it. A failure closes the
// connection, so a late reply cannot be taken as the answer to the next poll.
func (c *SnapshotClient) Identity(ctx context.Context) (map[int]uint16, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	registers, err := ReadIdentityRegisters(c.reader)
	if err != nil {
		_ = c.reader.Close()
		return nil, err
	}
	return registers, nil
}

// FirmwareScale replaces catalog scales for the versions in [MinVersion, BeforeVersion); a
// zero BeforeVersion means no upper end. Scales is keyed by a metric's first register, as in
// rescaledMetrics.
type FirmwareScale struct {
	Component     string
	MinVersion    uint16
	BeforeVersion uint16
	Scales        map[uint16]float64
}

func (s FirmwareScale) applies(version uint16) bool {
	return version >= s.MinVersion && (s.BeforeVersion == 0 || version < s.BeforeVersion)
}

// threePhaseFirmwareScales covers the energy counters, which count in 0.1 kWh before control
// board firmware 0x1098 and in whole kWh from it on. The registers are the same, so reading
// them at the wrong scale is off by exactly ten and looks plausible.
//
// Seen on one 30 kW unit: updating it from 0x1066 to 0x1135 turned lifetime load from
// 132711.2 into 13271.1 at the old scale, while power integrated over a day matched the daily
// counters at the old scale before it and at the new one after it. The exact version comes
// from other owners: 0x1098 has the new scale (davidrapan/ha-solarman#782,
// kbialek/deye-inverter-mqtt), a downgrade to 0x1095 brought the old one back (same issue),
// and 0x1096 still had it (Lewa-Reka/esphome-deye-inverter#118). 0x1097 is unverified. The
// generator counters read 0 on the 30 kW unit; kbialek/deye-inverter-mqtt lists them too.
var threePhaseFirmwareScales = []FirmwareScale{{
	Component:  "control_board",
	MinVersion: 0x1098,
	Scales: map[uint16]float64{
		0x0202: 1, // battery charge today
		0x0203: 1, // battery discharge today
		0x0204: 1, // battery charge, lifetime
		0x0206: 1, // battery discharge, lifetime
		0x0208: 1, // grid import today
		0x0209: 1, // grid export today
		0x020A: 1, // grid import, lifetime
		0x020C: 1, // grid export, lifetime
		0x020E: 1, // load today
		0x020F: 1, // load, lifetime
		0x0211: 1, // PV today
		0x0216: 1, // PV, lifetime
		0x0218: 1, // generator today
		0x0219: 1, // generator, lifetime
	},
}}

// ForFirmware returns this profile with the scales the given firmware uses. Always call it
// on the catalog profile, not on an earlier result: a downgrade has to restore the catalog.
// A firmware rule is more specific than the power unit, so it also overrides UnitScales.
func (p Profile) ForFirmware(versions map[string]uint16) Profile {
	for _, rule := range p.FirmwareScales {
		if rule.applies(versions[rule.Component]) {
			p.Metrics = rescaledMetrics(p.Metrics, rule.Scales)
			p.UnitScales = withoutScales(p.UnitScales, rule.Scales)
		}
	}
	return p
}

// withoutScales copies unit scales, leaving out the registers in overridden.
func withoutScales(unitScales map[uint16]map[uint16]float64, overridden map[uint16]float64) map[uint16]map[uint16]float64 {
	kept := make(map[uint16]map[uint16]float64, len(unitScales))
	for unit, scales := range unitScales {
		kept[unit] = maps.Clone(scales)
		for register := range overridden {
			delete(kept[unit], register)
		}
	}
	return kept
}

// FirmwareScaledSeries lists the series that cannot be decoded without knowing the firmware.
func (p Profile) FirmwareScaledSeries() []string {
	var keys []string
	for _, metric := range p.Metrics {
		for _, rule := range p.FirmwareScales {
			if _, ok := rule.Scales[metric.Registers[0]]; ok {
				keys = append(keys, metric.SeriesKey())
				break
			}
		}
	}
	return keys
}
