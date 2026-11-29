package deye

import (
	"fmt"
	"sort"
	"strings"
)

// AutoProfile asks for the profile to be chosen from the inverter's own device-type
// register rather than configured by hand.
const AutoProfile = "auto"

// The identity block. Register 0x0000 identifies the inverter class on every Deye model
// surveyed so far, and is the only cheap way to tell that a profile does not match the
// hardware: a mismatched profile reads every register successfully and publishes
// confident nonsense. The rest of the block carries model details whose layout is
// family-specific — see Profile.ExtendedIdentity.
const (
	deviceTypeRegister  = 0x0000
	identityBlockStart  = 0x0000
	identityBlockEnd    = 0x0017
	ratedPowerLowReg    = 0x0014
	ratedPowerHighReg   = 0x0015
	phaseAndMPPTReg     = 0x0016
	controlBoardFirmReg = 0x000D
	commBoardFirmReg    = 0x0011
)

// Identity is what the inverter reports about itself. Zero-valued fields mean "not
// available on this hardware" and are omitted from the info metric rather than published
// as junk.
type Identity struct {
	DeviceType   uint16
	DeviceClass  string
	RatedPowerW  float64
	Phases       int
	MPPTs        int
	ControlBoard string
	CommBoard    string
}

// Profile binds a metric catalog to the register blocks needed to satisfy it, plus the
// device-type values the catalog is valid for.
type Profile struct {
	Name string
	// Description is shown in flag help and startup logs.
	Description string
	// DeviceTypes are the values of register 0x0000 this catalog decodes correctly.
	DeviceTypes []uint16
	// ExtendedIdentity reports whether registers 0x000B-0x0017 carry the documented
	// rated-power / phase / MPPT / firmware layout. Confirmed on three-phase hardware.
	// Single-phase units answer the same registers with values that do not fit that
	// layout at all (0x0016 reads 0x1A08 there, which would decode as 8 phases and 10
	// MPPTs), so those fields are only trusted where a profile claims them.
	ExtendedIdentity bool
	Metrics          []Metric
	// RegisterBlocks are inclusive [start, end] ranges read to build one snapshot.
	RegisterBlocks [][2]int
}

// Accepts reports whether this profile claims the given device-type register value.
func (p Profile) Accepts(deviceType uint16) bool {
	for _, candidate := range p.DeviceTypes {
		if candidate == deviceType {
			return true
		}
	}
	return false
}

// Identity interprets a raw identity block for this profile. Values outside physically
// sensible ranges are dropped: a register that answers but means something else is more
// dangerous than one that does not answer at all, because it looks like data.
func (p Profile) Identity(registers map[int]uint16) Identity {
	identity := Identity{
		DeviceType:  registers[deviceTypeRegister],
		DeviceClass: DescribeDeviceType(registers[deviceTypeRegister]),
	}
	if !p.ExtendedIdentity {
		return identity
	}

	rated := float64(int32(uint32(registers[ratedPowerLowReg])|uint32(registers[ratedPowerHighReg])<<16)) * 0.1
	if rated >= 500 && rated <= 200_000 {
		identity.RatedPowerW = rated
	}
	if phases := int(registers[phaseAndMPPTReg] & 0x000F); phases >= 1 && phases <= 3 {
		identity.Phases = phases
	}
	if mppts := int(registers[phaseAndMPPTReg]&0x0F00) >> 8; mppts >= 1 && mppts <= 12 {
		identity.MPPTs = mppts
	}
	if raw := registers[controlBoardFirmReg]; raw != 0 && raw != 0xFFFF {
		identity.ControlBoard = fmt.Sprintf("0x%04X", raw)
	}
	if raw := registers[commBoardFirmReg]; raw != 0 && raw != 0xFFFF {
		identity.CommBoard = fmt.Sprintf("0x%04X", raw)
	}
	return identity
}

var profiles = map[string]Profile{
	SinglePhase.Name:  SinglePhase,
	ThreePhaseHV.Name: ThreePhaseHV,
}

// ProfileByName resolves a configured profile name. AutoProfile is not a profile and is
// rejected here; use ResolveProfile, which needs the device type to choose.
func ProfileByName(name string) (Profile, error) {
	profile, ok := profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("unknown profile %q, expected one of %s",
			name, strings.Join(append([]string{AutoProfile}, ProfileNames()...), ", "))
	}
	return profile, nil
}

// ProfileNames lists the selectable profiles in a stable order, excluding AutoProfile.
func ProfileNames() []string {
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ProfileForDeviceType finds the profile that decodes a given inverter class.
func ProfileForDeviceType(deviceType uint16) (Profile, bool) {
	for _, name := range ProfileNames() {
		if profile := profiles[name]; profile.Accepts(deviceType) {
			return profile, true
		}
	}
	return Profile{}, false
}

// ResolveProfile turns a requested profile name plus the inverter's device type into the
// profile to use. AutoProfile selects by hardware; any other name is honoured but still
// checked, so an explicit override cannot silently decode the wrong machine.
func ResolveProfile(requested string, deviceType uint16) (Profile, error) {
	if requested == AutoProfile {
		profile, ok := ProfileForDeviceType(deviceType)
		if !ok {
			return Profile{}, ErrUnsupportedDevice{DeviceType: deviceType}
		}
		return profile, nil
	}
	profile, err := ProfileByName(requested)
	if err != nil {
		return Profile{}, err
	}
	if !profile.Accepts(deviceType) {
		return Profile{}, ErrProfileMismatch{Profile: profile.Name, DeviceType: deviceType}
	}
	return profile, nil
}

// DescribeDeviceType names a device-type register value for diagnostics. Values come
// from the Solarman community register maps; unknown values are reported verbatim so a
// new model produces an actionable message rather than a silent misread.
func DescribeDeviceType(deviceType uint16) string {
	switch deviceType {
	case 0x0002, 0x0200:
		return "string inverter"
	case 0x0003, 0x0300:
		return "single-phase hybrid inverter"
	case 0x0004, 0x0400:
		return "microinverter"
	case 0x0005, 0x0500:
		return "low-voltage three-phase hybrid inverter"
	case 0x0006:
		return "high-voltage three-phase hybrid inverter"
	case 0x0007, 0x0600:
		return "high-voltage three-phase inverter 6-15kW"
	case 0x0008, 0x0601:
		return "high-voltage three-phase inverter 20-50kW"
	case 0x0103:
		return "off-grid inverter"
	case 0x0104:
		return "energy storage system"
	default:
		return fmt.Sprintf("unrecognised device type 0x%04X", deviceType)
	}
}

// ErrProfileMismatch reports that an explicitly requested profile does not decode the
// hardware it was pointed at.
type ErrProfileMismatch struct {
	Profile    string
	DeviceType uint16
}

func (e ErrProfileMismatch) Error() string {
	return fmt.Sprintf(
		"inverter reports device type 0x%04X (%s), which profile %q does not decode; "+
			"every metric would be silently wrong. Select a matching -profile",
		e.DeviceType, DescribeDeviceType(e.DeviceType), e.Profile,
	)
}

// ErrUnsupportedDevice reports that automatic selection found no profile for the hardware.
type ErrUnsupportedDevice struct {
	DeviceType uint16
}

func (e ErrUnsupportedDevice) Error() string {
	return fmt.Sprintf(
		"inverter reports device type 0x%04X (%s), which no profile decodes; "+
			"supported profiles are %s",
		e.DeviceType, DescribeDeviceType(e.DeviceType), strings.Join(ProfileNames(), ", "),
	)
}
