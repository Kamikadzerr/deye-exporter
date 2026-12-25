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
	// phase / MPPT / firmware layout. Confirmed on three-phase hardware. Single-phase
	// units answer the same registers with values that do not fit that layout at all
	// (0x0016 reads 0x1A08 there, which would decode as 8 phases and 10 MPPTs), so those
	// fields are only trusted where a profile claims them.
	ExtendedIdentity bool
	// RatedPowerRegisters locate the rated power in the identity block as {low word,
	// high word} of a 32-bit value in 0.1 W. Families keep it in different places, so
	// each profile names its own; nil means the location is unknown.
	RatedPowerRegisters []int
	// FirmwareRegisters locate each firmware version in the identity block, keyed by the
	// component name it is published under. Families order these registers differently, so
	// each profile names its own.
	FirmwareRegisters map[string]int
	// FirmwareScales lists scales that only some firmware versions use. The catalog holds the
	// default; ForFirmware applies the ones a unit's version calls for.
	FirmwareScales []FirmwareScale
	// UnitScales replaces catalog scales by the power unit the inverter reports in
	// acPowerUnitRegister: unit, then a metric's first register, then its scale. A unit that
	// is not listed leaves the catalog scale in place.
	UnitScales map[uint16]map[uint16]float64
	// Settings are the inverter settings published by name. They are part of the snapshot.
	Settings []Setting
	// SettingsArea are inclusive ranges read now and then to notice any change of the
	// inverter's settings, known or not. LiveInSettings are the measurements among them.
	SettingsArea   [][2]int
	LiveInSettings [][2]int
	// SparePVStrings are the solar inputs in the catalog above the number the inverter reports.
	// WithPVStrings sets them.
	SparePVStrings []string
	// Omissions lists what the inverter can say does not apply to it. See rules.go.
	Omissions []Omission
	// MinRatedPowerW and MaxRatedPowerW bound, as the half-open range [min, max), the
	// ratings whose register scaling this catalog matches. Zero means unbounded. They
	// choose between profiles that share a device type, and reject a forced profile on
	// hardware it would misread.
	MinRatedPowerW float64
	MaxRatedPowerW float64
	Metrics        []Metric
	// RegisterBlocks are inclusive [start, end] ranges read to build one snapshot.
	RegisterBlocks [][2]int
	// OptionalRegisters are inclusive ranges inside RegisterBlocks that hold settings and no
	// metric. An inverter that never answers them is polled without them.
	OptionalRegisters [][2]int
}

// RatedPowerW reads the inverter's rating from this profile's rating registers. It
// reports false when the location is unknown or the value is physically implausible,
// because a register that answers but means something else looks like data.
func (p Profile) RatedPowerW(registers map[int]uint16) (float64, bool) {
	if len(p.RatedPowerRegisters) != 2 {
		return 0, false
	}
	raw := uint32(registers[p.RatedPowerRegisters[0]]) | uint32(registers[p.RatedPowerRegisters[1]])<<16
	rated := float64(int32(raw)) * 0.1
	if rated < 500 || rated > 200_000 {
		return 0, false
	}
	return rated, true
}

// FitsRating reports whether a rating falls inside this profile's [min, max) range.
func (p Profile) FitsRating(ratedPowerW float64) bool {
	if p.MinRatedPowerW > 0 && ratedPowerW < p.MinRatedPowerW {
		return false
	}
	if p.MaxRatedPowerW > 0 && ratedPowerW >= p.MaxRatedPowerW {
		return false
	}
	return true
}

func (p Profile) describeRatingRange() string {
	switch {
	case p.MinRatedPowerW > 0 && p.MaxRatedPowerW > 0:
		return fmt.Sprintf("%.0f W up to %.0f W", p.MinRatedPowerW, p.MaxRatedPowerW)
	case p.MinRatedPowerW > 0:
		return fmt.Sprintf("%.0f W and above", p.MinRatedPowerW)
	case p.MaxRatedPowerW > 0:
		return fmt.Sprintf("below %.0f W", p.MaxRatedPowerW)
	default:
		return "any rating"
	}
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
	if rated, ok := p.RatedPowerW(registers); ok {
		identity.RatedPowerW = rated
	}
	if !p.ExtendedIdentity {
		return identity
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
	SinglePhase.Name:        SinglePhase,
	SinglePhase12To16K.Name: SinglePhase12To16K,
	ThreePhaseHV.Name:       ThreePhaseHV,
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

// profilesForDeviceType lists, in name order, every profile that claims an inverter class.
func profilesForDeviceType(deviceType uint16) []Profile {
	var matching []Profile
	for _, name := range ProfileNames() {
		if profile := profiles[name]; profile.Accepts(deviceType) {
			matching = append(matching, profile)
		}
	}
	return matching
}

// ResolveProfile turns a requested profile name plus the inverter's identity block into
// the profile to use. AutoProfile selects by hardware: the device type, and where several
// profiles share it, the rating. Any other name is honoured but still checked against
// both, so an explicit override cannot silently decode the wrong machine.
func ResolveProfile(requested string, identityRegisters map[int]uint16) (Profile, error) {
	deviceType := identityRegisters[deviceTypeRegister]
	if requested == AutoProfile {
		candidates := profilesForDeviceType(deviceType)
		switch len(candidates) {
		case 0:
			return Profile{}, ErrUnsupportedDevice{DeviceType: deviceType}
		case 1:
			return candidates[0], nil
		}
		// Profiles sharing a device type differ only in register scaling, and the rating
		// decides between them. An unreadable rating falls back to the profile without a
		// lower bound, the historical default, rather than guessing.
		for _, candidate := range candidates {
			if rated, ok := candidate.RatedPowerW(identityRegisters); ok && candidate.FitsRating(rated) {
				return candidate, nil
			}
		}
		for _, candidate := range candidates {
			if candidate.MinRatedPowerW == 0 {
				return candidate, nil
			}
		}
		return Profile{}, ErrUnsupportedDevice{DeviceType: deviceType}
	}
	profile, err := ProfileByName(requested)
	if err != nil {
		return Profile{}, err
	}
	if !profile.Accepts(deviceType) {
		return Profile{}, ErrProfileMismatch{Profile: profile.Name, DeviceType: deviceType}
	}
	if rated, ok := profile.RatedPowerW(identityRegisters); ok && !profile.FitsRating(rated) {
		return Profile{}, ErrRatingMismatch{Profile: profile.Name, RatedPowerW: rated, Covers: profile.describeRatingRange()}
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

// ErrRatingMismatch reports that an explicitly requested profile fits the device type but
// not the inverter's rating, so it would read the right registers at the wrong scale.
type ErrRatingMismatch struct {
	Profile     string
	RatedPowerW float64
	Covers      string
}

func (e ErrRatingMismatch) Error() string {
	return fmt.Sprintf(
		"inverter is rated %.0f W, but profile %q covers %s; its power and current "+
			"registers would be read at the wrong scale. Use -profile %s or a matching profile",
		e.RatedPowerW, e.Profile, e.Covers, AutoProfile,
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
