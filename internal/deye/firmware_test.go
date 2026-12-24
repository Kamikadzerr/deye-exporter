package deye

import (
	"context"
	"errors"
	"maps"
	"testing"
)

// The register values below are what one unit of each class reported on 2026-12-24.
func TestFirmwareVersionsReadsEachFamilysOwnRegisters(t *testing.T) {
	tests := []struct {
		name      string
		profile   Profile
		registers map[int]uint16
		want      map[string]string
	}{
		{
			name:    "single-phase",
			profile: SinglePhase,
			registers: map[int]uint16{
				0x0000: 0x0003, 0x000A: 0x0003, 0x000B: 0x1724, 0x000C: 0x0000, 0x000D: 0x6026, 0x000E: 0xC371,
				0x000F: 0x0002, 0x0011: 0x0001, 0x0012: 0x0203,
			},
			want: map[string]string{
				"control_board":           "0x6026",
				"control_board_auxiliary": "0x1724",
				"comm_board":              "0xC371",
				"comm_board_field2":       "0x0003",
			},
		},
		{
			name:    "single-phase-12-16k",
			profile: SinglePhase12To16K,
			registers: map[int]uint16{
				0x0000: 0x0003, 0x000A: 0x0000, 0x000B: 0x1727, 0x000C: 0x0000, 0x000D: 0x9028, 0x000E: 0xC382,
				0x000F: 0x0000, 0x0011: 0x0002, 0x0012: 0x0301,
			},
			want: map[string]string{
				"control_board":           "0x9028",
				"control_board_auxiliary": "0x1727",
				"comm_board":              "0xC382",
			},
		},
		{
			name:    "three-phase-hv",
			profile: ThreePhaseHV,
			registers: map[int]uint16{
				0x0000: 0x0006, 0x000A: 0x0015, 0x000B: 0x1D08, 0x000C: 0x0000, 0x000D: 0x0B1D, 0x000E: 0x3102,
				0x000F: 0x1135, 0x0010: 0x0000, 0x0011: 0x2001, 0x0012: 0xC054,
			},
			want: map[string]string{
				"control_board":           "0x1135",
				"control_board_field2":    "0x3102",
				"control_board_auxiliary": "0x1D08",
				"comm_board":              "0xC054",
				"comm_board_field2":       "0x2001",
				"auxiliary_mcu":           "0x0B1D",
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
	if want := map[string]string{"control_board": "0x6026"}; !maps.Equal(got, want) {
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
