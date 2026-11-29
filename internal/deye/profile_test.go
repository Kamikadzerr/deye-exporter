package deye

import (
	"errors"
	"strings"
	"testing"
)

type identityReader struct {
	registers map[int]uint16
	readErr   error
}

func (r *identityReader) Read(start, count int) (map[int]uint16, error) {
	if r.readErr != nil {
		return nil, r.readErr
	}
	values := make(map[int]uint16, count)
	for offset := 0; offset < count; offset++ {
		if value, ok := r.registers[start+offset]; ok {
			values[start+offset] = value
		}
	}
	return values, nil
}

func (r *identityReader) Close() error { return nil }

// identityFor builds an identity block that a profile should be auto-selected for: its
// device type plus, where the profile is bounded by rating, a rating inside its range.
func identityFor(profile Profile, deviceType uint16) map[int]uint16 {
	registers := map[int]uint16{deviceTypeRegister: deviceType}
	if len(profile.RatedPowerRegisters) == 2 {
		rated := profile.MinRatedPowerW
		if rated == 0 {
			rated = 8000
		}
		raw := uint32(rated * 10)
		registers[profile.RatedPowerRegisters[0]] = uint16(raw)
		registers[profile.RatedPowerRegisters[1]] = uint16(raw >> 16)
	}
	return registers
}

func TestResolveProfileAutoSelectsByDeviceType(t *testing.T) {
	for _, name := range ProfileNames() {
		want, err := ProfileByName(name)
		if err != nil {
			t.Fatalf("ProfileByName(%q) error = %v", name, err)
		}
		for _, deviceType := range want.DeviceTypes {
			got, err := ResolveProfile(AutoProfile, identityFor(want, deviceType))
			if err != nil {
				t.Fatalf("auto on device type 0x%04X: %v", deviceType, err)
			}
			if got.Name != want.Name {
				t.Fatalf("auto on 0x%04X chose %q, want %q", deviceType, got.Name, want.Name)
			}
		}
	}
}

func TestResolveProfileAutoRejectsUnknownHardware(t *testing.T) {
	_, err := ResolveProfile(AutoProfile, map[int]uint16{deviceTypeRegister: 0x0104})
	var unsupported ErrUnsupportedDevice
	if !errors.As(err, &unsupported) {
		t.Fatalf("error = %v (%T), want ErrUnsupportedDevice", err, err)
	}
	// The message must name what was found, or an operator cannot act on it.
	for _, want := range []string{"0x0104", "energy storage system"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
}

// An explicit profile is still checked. This is the case that produced a dashboard of
// confident, wrong numbers before the guard existed.
func TestResolveProfileRejectsForcedMismatch(t *testing.T) {
	_, err := ResolveProfile(SinglePhase.Name, map[int]uint16{deviceTypeRegister: 0x0006})
	var mismatch ErrProfileMismatch
	if !errors.As(err, &mismatch) {
		t.Fatalf("error = %v (%T), want ErrProfileMismatch", err, err)
	}
	for _, want := range []string{"0x0006", "high-voltage three-phase", "single-phase"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
}

func TestResolveProfileHonoursMatchingOverride(t *testing.T) {
	profile, err := ResolveProfile(ThreePhaseHV.Name, map[int]uint16{deviceTypeRegister: 0x0006})
	if err != nil || profile.Name != ThreePhaseHV.Name {
		t.Fatalf("ResolveProfile() = %q, %v; want %q, nil", profile.Name, err, ThreePhaseHV.Name)
	}
}

// Two single-phase families report the same device type but scale grid, CT and load
// power and battery current differently, so the rating decides between them.
func TestResolveProfileChoosesSinglePhaseFamilyByRating(t *testing.T) {
	tests := []struct {
		name      string
		registers map[int]uint16
		want      string
	}{
		{"8 kW SG04LP1", singlePhase8KIdentity, SinglePhase.Name},
		{"16 kW", map[int]uint16{0x0000: 0x0003, 0x0010: 0x7100, 0x0011: 0x0002}, SinglePhase12To16K.Name},
		{"12 kW boundary", map[int]uint16{0x0000: 0x0003, 0x0010: 0xD4C0, 0x0011: 0x0001}, SinglePhase12To16K.Name},
		{"16 kW legacy device type", map[int]uint16{0x0000: 0x0300, 0x0010: 0x7100, 0x0011: 0x0002}, SinglePhase12To16K.Name},
		// An unreadable rating keeps the historical map rather than guessing.
		{"unreadable rating", map[int]uint16{0x0000: 0x0003}, SinglePhase.Name},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			profile, err := ResolveProfile(AutoProfile, test.registers)
			if err != nil {
				t.Fatalf("ResolveProfile() error = %v", err)
			}
			if profile.Name != test.want {
				t.Fatalf("ResolveProfile() = %q, want %q", profile.Name, test.want)
			}
		})
	}
}

// A forced profile is still checked against the rating: forcing the SG04LP1 map onto a
// 16 kW unit is exactly the factor-of-ten error this check exists to stop.
func TestResolveProfileRejectsForcedProfileThatContradictsRating(t *testing.T) {
	tests := []struct {
		profile   string
		registers map[int]uint16
		mentions  []string
	}{
		{SinglePhase.Name, map[int]uint16{0x0000: 0x0003, 0x0010: 0x7100, 0x0011: 0x0002}, []string{"16000 W", SinglePhase.Name}},
		{SinglePhase12To16K.Name, singlePhase8KIdentity, []string{"8000 W", SinglePhase12To16K.Name}},
	}
	for _, test := range tests {
		t.Run(test.profile, func(t *testing.T) {
			_, err := ResolveProfile(test.profile, test.registers)
			var mismatch ErrRatingMismatch
			if !errors.As(err, &mismatch) {
				t.Fatalf("error = %v (%T), want ErrRatingMismatch", err, err)
			}
			for _, want := range test.mentions {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not mention %q", err.Error(), want)
				}
			}
		})
	}
}

func TestResolveProfileHonoursForcedFamilyWhenRatingUnreadable(t *testing.T) {
	profile, err := ResolveProfile(SinglePhase12To16K.Name, map[int]uint16{0x0000: 0x0003})
	if err != nil || profile.Name != SinglePhase12To16K.Name {
		t.Fatalf("ResolveProfile() = %q, %v; want %q, nil", profile.Name, err, SinglePhase12To16K.Name)
	}
}

func TestResolveProfileRejectsUnknownName(t *testing.T) {
	if _, err := ResolveProfile("two-phase", map[int]uint16{deviceTypeRegister: 0x0003}); err == nil {
		t.Fatal("ResolveProfile() error = nil, want unknown profile error")
	}
}

func TestReadIdentityRegistersRequiresDeviceType(t *testing.T) {
	reader := &identityReader{registers: map[int]uint16{0x0001: 1}}
	if _, err := ReadIdentityRegisters(reader); err == nil ||
		!strings.Contains(err.Error(), "device type register") {
		t.Fatalf("ReadIdentityRegisters() error = %v, want missing device type", err)
	}
}

func TestReadIdentityRegistersReportsTransportFailure(t *testing.T) {
	reader := &identityReader{readErr: errors.New("offline")}
	if _, err := ReadIdentityRegisters(reader); err == nil ||
		!strings.Contains(err.Error(), "read identity registers") {
		t.Fatalf("ReadIdentityRegisters() error = %v, want transport failure", err)
	}
}

// Values captured from the live 30 kW SG01HP3.
func TestIdentityDecodesThreePhaseHardware(t *testing.T) {
	identity := ThreePhaseHV.Identity(map[int]uint16{
		0x0000: 0x0006,
		0x0014: 37856, 0x0015: 4, // 300000 x 0.1
		0x0016: 0x0303, // 3 phases, 3 MPPTs
		0x000D: 2845, 0x0011: 8193,
	})
	if identity.RatedPowerW != 30000 {
		t.Errorf("RatedPowerW = %v, want 30000", identity.RatedPowerW)
	}
	if identity.Phases != 3 || identity.MPPTs != 3 {
		t.Errorf("phases/mppts = %d/%d, want 3/3", identity.Phases, identity.MPPTs)
	}
	if identity.DeviceClass != "high-voltage three-phase hybrid inverter" {
		t.Errorf("DeviceClass = %q", identity.DeviceClass)
	}
	if identity.ControlBoard == "" || identity.CommBoard == "" {
		t.Errorf("firmware labels empty: %q / %q", identity.ControlBoard, identity.CommBoard)
	}
}

// Values captured from the live SG04LP1. These registers answer, but with a layout that
// is not the three-phase family's: 0x0016 = 0x1A08 would decode as 8 phases and 10 MPPTs,
// and 0x0014/0x0015 as a 65 kW single-phase hybrid. Publishing any of it would be worse
// than publishing nothing, because it looks like data. The single-phase family keeps its
// rating at 0x0010/0x0011 instead (0x00013880 x 0.1 W = 8 kW here), and only that is read.
func TestIdentityDropsExtendedFieldsOnSinglePhase(t *testing.T) {
	identity := SinglePhase.Identity(map[int]uint16{
		0x0000: 0x0003,
		0x0010: 0x3880, 0x0011: 1,
		0x0014: 255, 0x0015: 10,
		0x0016: 0x1A08,
		0x000D: 24614,
	})
	if identity.DeviceClass != "single-phase hybrid inverter" {
		t.Errorf("DeviceClass = %q", identity.DeviceClass)
	}
	if identity.RatedPowerW != 8000 {
		t.Errorf("RatedPowerW = %v, want 8000 from 0x0010/0x0011", identity.RatedPowerW)
	}
	if identity.Phases != 0 || identity.MPPTs != 0 {
		t.Errorf("extended identity leaked: phases=%d mppts=%d", identity.Phases, identity.MPPTs)
	}
	if identity.ControlBoard != "" || identity.CommBoard != "" {
		t.Errorf("firmware leaked: %q / %q", identity.ControlBoard, identity.CommBoard)
	}
}

// Even where the layout is right, an out-of-range value must be dropped rather than
// published — a register that answers but means something else looks like data.
func TestIdentityRejectsImplausibleExtendedValues(t *testing.T) {
	identity := ThreePhaseHV.Identity(map[int]uint16{
		0x0000: 0x0006,
		0x0014: 0, 0x0015: 0, // 0 W
		0x0016: 0x0F0F, // 15 phases, 15 MPPTs
	})
	if identity.RatedPowerW != 0 || identity.Phases != 0 || identity.MPPTs != 0 {
		t.Fatalf("implausible values published: rated=%v phases=%d mppts=%d",
			identity.RatedPowerW, identity.Phases, identity.MPPTs)
	}
}

// The three-phase catalog exists because the single-phase one silently misreads this
// hardware. Pin the scales that differ between the LV and HV variants: applying the LV
// choice to an HV unit is wrong by a factor of ten while still looking plausible.
func TestThreePhaseHighVoltageScales(t *testing.T) {
	for _, test := range []struct {
		metric string
		labels map[string]string
		scale  float64
		reg    uint16
	}{
		{"deye_battery_voltage", nil, 0.1, 0x024B},
		{"deye_battery_current", nil, 0.01, 0x024F},
		{"deye_battery_power", nil, 10, 0x024E},
		{"deye_pv_power", map[string]string{"string": "1"}, 10, 0x02A0},
		{"deye_pv_power", map[string]string{"string": "2"}, 10, 0x02A1},
	} {
		found := false
		for _, metric := range ThreePhaseHV.Metrics {
			if metric.Name != test.metric || !sameLabels(metric.Labels, test.labels) {
				continue
			}
			found = true
			if metric.Scale != test.scale {
				t.Errorf("%s%v scale = %v, want %v", test.metric, test.labels, metric.Scale, test.scale)
			}
			if metric.Registers[0] != test.reg {
				t.Errorf("%s%v register = 0x%04X, want 0x%04X", test.metric, test.labels, metric.Registers[0], test.reg)
			}
		}
		if !found {
			t.Errorf("three-phase catalog is missing %q%v", test.metric, test.labels)
		}
	}
}

func TestThreePhaseBatteryChargingDirection(t *testing.T) {
	metric := metricByNameInProfile(t, ThreePhaseHV, "deye_battery_current")
	got, err := Decode(metric, map[int]uint16{0x024F: 0xFE8A}) // raw -374 while charging
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if got != -3.74 {
		t.Fatalf("deye_battery_current = %v, want -3.74 A charging", got)
	}
}

func sameLabels(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		if got[key] != value {
			return false
		}
	}
	return true
}
