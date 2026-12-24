package deye

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"testing"
)

// The register values below are what one unit of each class reported on 2026-12-24.
func TestFirmwareVersionsReadsEachFamilysOwnRegisters(t *testing.T) {
	tests := []struct {
		name      string
		profile   Profile
		registers map[int]uint16
		want      map[string]uint16
	}{
		{
			name:    "single-phase",
			profile: SinglePhase,
			registers: map[int]uint16{
				0x0000: 0x0003, 0x000A: 0x0003, 0x000B: 0x1724, 0x000C: 0x0000, 0x000D: 0x6026, 0x000E: 0xC371,
				0x000F: 0x0002, 0x0011: 0x0001, 0x0012: 0x0203,
			},
			want: map[string]uint16{
				"control_board":           0x6026,
				"control_board_auxiliary": 0x1724,
				"comm_board":              0xC371,
				"comm_board_field2":       0x0003,
			},
		},
		{
			name:    "single-phase-12-16k",
			profile: SinglePhase12To16K,
			registers: map[int]uint16{
				0x0000: 0x0003, 0x000A: 0x0000, 0x000B: 0x1727, 0x000C: 0x0000, 0x000D: 0x9028, 0x000E: 0xC382,
				0x000F: 0x0000, 0x0011: 0x0002, 0x0012: 0x0301,
			},
			want: map[string]uint16{
				"control_board":           0x9028,
				"control_board_auxiliary": 0x1727,
				"comm_board":              0xC382,
			},
		},
		{
			name:    "three-phase-hv",
			profile: ThreePhaseHV,
			registers: map[int]uint16{
				0x0000: 0x0006, 0x000A: 0x0015, 0x000B: 0x1D08, 0x000C: 0x0000, 0x000D: 0x0B1D, 0x000E: 0x3102,
				0x000F: 0x1135, 0x0010: 0x0000, 0x0011: 0x2001, 0x0012: 0xC054,
			},
			want: map[string]uint16{
				"control_board":           0x1135,
				"control_board_field2":    0x3102,
				"control_board_auxiliary": 0x1D08,
				"comm_board":              0xC054,
				"comm_board_field2":       0x2001,
				"auxiliary_mcu":           0x0B1D,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.profile.FirmwareVersions(test.registers)
			if err != nil {
				t.Fatalf("FirmwareVersions: %v", err)
			}
			if !maps.Equal(got, test.want) {
				t.Fatalf("FirmwareVersions = %v, want %v", got, test.want)
			}
		})
	}
}

func TestFirmwareVersionsOmitsUnsetRegisters(t *testing.T) {
	got, err := SinglePhase.FirmwareVersions(map[int]uint16{0x0000: 0x0003, 0x000D: 0x6026, 0x000E: 0xFFFF})
	if err != nil {
		t.Fatalf("FirmwareVersions: %v", err)
	}
	if want := map[string]uint16{"control_board": 0x6026}; !maps.Equal(got, want) {
		t.Fatalf("FirmwareVersions = %v, want %v", got, want)
	}
}

// While an inverter restarts, which is exactly what a firmware update makes it do, its
// registers can briefly read as zero or garbage. That must not be recorded as a version.
func TestFirmwareVersionsRejectsBlocksThatAreNotAnIdentity(t *testing.T) {
	tests := []struct {
		name      string
		registers map[int]uint16
	}{
		{"device type of another family", map[int]uint16{0x0000: 0x0006, 0x000D: 0x6026}},
		{"device type reads zero", map[int]uint16{0x0000: 0x0000, 0x000D: 0x6026}},
		{"no version set", map[int]uint16{0x0000: 0x0003}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got, err := SinglePhase.FirmwareVersions(test.registers); err == nil {
				t.Fatalf("FirmwareVersions = %v, want an error", got)
			}
		})
	}
}

func TestEveryProfileReadsItsFirmwareFromTheIdentityBlock(t *testing.T) {
	for _, name := range ProfileNames() {
		profile, err := ProfileByName(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := profile.FirmwareRegisters["control_board"]; !ok {
			t.Errorf("%s has no control_board firmware register", name)
		}
		for component, address := range profile.FirmwareRegisters {
			if address < identityBlockStart || address > identityBlockEnd {
				t.Errorf("%s: %s register 0x%04X is outside the identity block", name, component, address)
			}
		}
	}
}

type identitySequenceReader struct {
	registers map[int]uint16
	err       error
	reads     int
	closes    int
}

func (r *identitySequenceReader) Read(start, count int) (map[int]uint16, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	values := make(map[int]uint16, count)
	for address := start; address < start+count; address++ {
		values[address] = r.registers[address]
	}
	return values, nil
}

func (r *identitySequenceReader) Close() error {
	r.closes++
	return nil
}

func TestSnapshotClientReadsIdentity(t *testing.T) {
	reader := &identitySequenceReader{registers: map[int]uint16{0x0000: 0x0003, 0x000D: 0x9028}}
	client := NewSnapshotClientWithReader(reader, 2, SinglePhase12To16K)
	registers, err := client.Identity(context.Background())
	if err != nil {
		t.Fatalf("Identity: %v", err)
	}
	if registers[0x000D] != 0x9028 || reader.reads != 1 || reader.closes != 0 {
		t.Fatalf("register 0x000D = 0x%04X after %d reads and %d closes", registers[0x000D], reader.reads, reader.closes)
	}
}

// A late reply to a failed request must not be taken as the answer to the next poll, so the
// connection cannot outlive the error. One attempt only: this read is optional.
func TestSnapshotClientClosesConnectionWhenIdentityReadFails(t *testing.T) {
	failure := errors.New("timeout")
	reader := &identitySequenceReader{err: failure}
	client := NewSnapshotClientWithReader(reader, 3, SinglePhase)
	if _, err := client.Identity(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Identity error = %v, want %v", err, failure)
	}
	if reader.reads != 1 || reader.closes != 1 {
		t.Fatalf("reads = %d, closes = %d, want 1 and 1", reader.reads, reader.closes)
	}
}

// One 30 kW unit read 1327112 in its lifetime load counter before the update from 0x1066 to
// 0x1135 and 132711 after it, for the same energy. Owners of other units report the same
// change between 0x1096 and 0x1122, and its undoing by a downgrade from 0x1098 to 0x1095.
func TestThreePhaseEnergyScaleFollowsFirmware(t *testing.T) {
	tests := []struct {
		version uint16
		raw     uint32
		want    float64
	}{
		{0x1066, 1327112, 132711.2},
		{0x1097, 1327112, 132711.2},
		{0x1098, 132711, 132711},
		{0x1135, 132711, 132711},
	}
	for _, test := range tests {
		registers := make(map[int]uint16)
		for _, metric := range ThreePhaseHV.Metrics {
			for _, address := range metric.Registers {
				registers[int(address)] = 0
			}
		}
		registers[0x020F], registers[0x0210] = uint16(test.raw), uint16(test.raw>>16)
		values, err := DecodeAll(ThreePhaseHV.ForFirmware(map[string]uint16{"control_board": test.version}), registers)
		if err != nil {
			t.Fatal(err)
		}
		if got := values["deye_total_load_consumption"]; math.Abs(got-test.want) > 1e-6 {
			t.Errorf("firmware 0x%04X: lifetime load = %v, want %v", test.version, got, test.want)
		}
	}
}

func TestNewThreePhaseFirmwareRescalesEveryEnergyCounterAndNothingElse(t *testing.T) {
	updated := ThreePhaseHV.ForFirmware(map[string]uint16{"control_board": 0x1098})
	var rescaled []string
	for index, metric := range updated.Metrics {
		original := ThreePhaseHV.Metrics[index]
		if metric.Unit == "kWh" {
			rescaled = append(rescaled, metric.SeriesKey())
			if original.Scale != 0.1 || metric.Scale != 1 {
				t.Errorf("%s scale %v -> %v, want 0.1 -> 1", metric.SeriesKey(), original.Scale, metric.Scale)
			}
			continue
		}
		if metric.Scale != original.Scale {
			t.Errorf("%s scale changed %v -> %v", metric.SeriesKey(), original.Scale, metric.Scale)
		}
	}
	slices.Sort(rescaled)
	dependent := ThreePhaseHV.FirmwareScaledSeries()
	slices.Sort(dependent)
	if len(rescaled) != 14 || !slices.Equal(rescaled, dependent) {
		t.Errorf("rescaled series %v, declared as firmware dependent %v", rescaled, dependent)
	}
}

// These series are withheld while the firmware is unknown, so the list must stay exact.
func TestSinglePhaseFirmwareDependentSeries(t *testing.T) {
	if series := SinglePhase.FirmwareScaledSeries(); len(series) != 0 {
		t.Errorf("single-phase declares firmware dependent series %v", series)
	}
	if series := SinglePhase12To16K.FirmwareScaledSeries(); !slices.Equal(series, []string{"deye_battery_current"}) {
		t.Errorf("single-phase-12-16k declares firmware dependent series %v, want only deye_battery_current", series)
	}
}

// Without the version that chooses the scales, the block cannot be used, however much of
// the rest is readable.
func TestFirmwareVersionsRequiresTheVersionThatChoosesScales(t *testing.T) {
	registers := map[int]uint16{0x0000: 0x0006, 0x000E: 0x3102, 0x000F: 0x0000, 0x0012: 0xC054}
	if got, err := ThreePhaseHV.FirmwareVersions(registers); err == nil {
		t.Fatalf("FirmwareVersions = %v, want an error", got)
	}
}
