package deye

import (
	"context"
	"fmt"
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

// FirmwareVersions returns the firmware version of each component, keyed by component name,
// as the raw register in hex. Deye Cloud and the LCD may show the same version in another
// form. Components that read as unset are left out.
//
// An inverter restarts during a firmware update and can briefly answer with zeros or
// garbage, so a block without this profile's device type, or without any version, is an
// error rather than a new version.
func (p Profile) FirmwareVersions(registers map[int]uint16) (map[string]string, error) {
	if deviceType := registers[deviceTypeRegister]; !p.Accepts(deviceType) {
		return nil, fmt.Errorf("read firmware versions: device type 0x%04X does not belong to profile %s", deviceType, p.Name)
	}
	versions := make(map[string]string, len(p.FirmwareRegisters))
	for component, address := range p.FirmwareRegisters {
		if raw := registers[address]; raw != 0 && raw != 0xFFFF {
			versions[component] = fmt.Sprintf("0x%04X", raw)
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("read firmware versions: no version register is set")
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
