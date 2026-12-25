package deye

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestSettingValues(t *testing.T) {
	type row struct {
		setting  string
		register int
		raw      uint16
		want     string
	}
	check := func(profile Profile, rows []row) {
		t.Helper()
		named := make(map[string]bool)
		for _, test := range rows {
			named[test.setting] = true
			values := profile.SettingValues(map[int]uint16{test.register: test.raw})
			if values[test.setting] != test.want || len(values) != 1 {
				t.Errorf("%s: 0x%04X = %d gives %v, want only %s = %s", profile.Name, test.register, test.raw, values, test.setting, test.want)
			}
		}
		if len(profile.Settings) != len(named) {
			t.Errorf("%s has %d settings, the test covers %d", profile.Name, len(profile.Settings), len(named))
		}
	}
	singlePhase := []row{
		{"grid_type", 0x011E, 0, "single_phase"}, {"grid_type", 0x011E, 1, "split_phase"},
		{"grid_type", 0x011E, 2, "three_phase_120_208"}, {"grid_type", 0x011E, 3, "single_phase_120"},
		{"power_step", 0x0036, 1, "1w"}, {"power_step", 0x0036, 10, "10w"},
		{"battery_type", 0x00C8, 0, "lead_acid"}, {"battery_type", 0x00C8, 1, "lithium"},
		{"battery_control", 0x00D5, 0, "voltage"}, {"battery_control", 0x00D5, 1, "percentage"}, {"battery_control", 0x00D5, 2, "no_battery"},
		{"generator_port", 0x00EB, 0, "generator"}, {"generator_port", 0x00EB, 1, "smart_load"}, {"generator_port", 0x00EB, 2, "micro_inverter"},
		{"work_mode", 0x00F4, 0, "selling_first"}, {"work_mode", 0x00F4, 1, "zero_export_to_load"}, {"work_mode", 0x00F4, 2, "zero_export_to_ct"},
		{"work_mode", 0x00F4, 7, "7"},
		{"solar_sell", 0x00F7, 0, "off"}, {"solar_sell", 0x00F7, 1, "on"},
		{"time_of_use", 0x00F8, 0x00FE, "off"}, {"time_of_use", 0x00F8, 0x00FF, "on"},
		{"external_meter", 0x0146, 0x2600, "off"}, {"external_meter", 0x0146, 0x2601, "on"},
	}
	check(SinglePhase, singlePhase)
	check(SinglePhase12To16K, singlePhase)
	check(ThreePhaseHV, []row{
		{"battery_type", 0x0062, 0, "lead_acid"}, {"battery_type", 0x0062, 1, "lithium"},
		{"battery_control", 0x006F, 0, "voltage"}, {"battery_control", 0x006F, 1, "percentage"}, {"battery_control", 0x006F, 2, "no_battery"},
		{"generator_port", 0x0085, 0, "generator"}, {"generator_port", 0x0085, 1, "smart_load"}, {"generator_port", 0x0085, 2, "micro_inverter"},
		{"work_mode", 0x008E, 0, "selling_first"}, {"work_mode", 0x008E, 1, "zero_export_to_load"}, {"work_mode", 0x008E, 2, "zero_export_to_ct"},
		{"solar_sell", 0x0091, 0, "off"}, {"solar_sell", 0x0091, 1, "on"},
		{"time_of_use", 0x0092, 0x00FE, "off"}, {"time_of_use", 0x0092, 0x00FF, "on"},
	})
}

func TestEverySettingIsInTheSnapshot(t *testing.T) {
	for _, profile := range profiles {
		for _, setting := range profile.Settings {
			if !coveredByBlocks(profile, setting.Register) {
				t.Errorf("%s: %s at 0x%04X is never read", profile.Name, setting.Name, setting.Register)
			}
		}
	}
}

func TestWatchedRegisters(t *testing.T) {
	for _, test := range []struct {
		profile Profile
		count   int
		in, out []int
	}{
		{SinglePhase, 139, []int{0x00C8, 0x0137, 0x0144, 0x0146, 0x015E}, []int{0x00C7, 0x0138, 0x013D, 0x0143, 0x015F}},
		{SinglePhase12To16K, 139, []int{0x0146}, []int{0x013D}},
		{ThreePhaseHV, 373, []int{0x003C, 0x0041, 0x00D1, 0x00E0, 0x01C1}, []int{0x003E, 0x0040, 0x00D2, 0x00DF, 0x01C2}},
	} {
		watched := test.profile.WatchedRegisters()
		if len(watched) != test.count {
			t.Errorf("%s watches %d registers, want %d", test.profile.Name, len(watched), test.count)
		}
		for _, address := range test.in {
			if !slices.Contains(watched, address) {
				t.Errorf("%s does not watch 0x%04X", test.profile.Name, address)
			}
		}
		for _, address := range append(test.out, 0x0003, 0x0004, 0x0005, 0x0006, 0x0007) { // the last five hold the serial number
			if slices.Contains(watched, address) {
				t.Errorf("%s watches 0x%04X", test.profile.Name, address)
			}
		}
	}
}

type countingReader struct {
	counts []int
	fail   bool
	closed int
}

func (r *countingReader) Read(start, count int) (map[int]uint16, error) {
	r.counts = append(r.counts, count)
	if r.fail {
		return nil, errors.New("timeout")
	}
	values := make(map[int]uint16, count)
	for address := start; address < start+count; address++ {
		values[address] = uint16(address)
	}
	return values, nil
}

func (r *countingReader) Close() error { r.closed++; return nil }

func TestSettingsBlocksCoverTheArea(t *testing.T) {
	for _, test := range []struct {
		profile Profile
		want    [][2]int
	}{
		{SinglePhase, [][2]int{{0x00C8, 0x012B}, {0x012C, 0x015E}}},
		{ThreePhaseHV, [][2]int{{0x003C, 0x009F}, {0x00A0, 0x0103}, {0x0104, 0x0167}, {0x0168, 0x01C1}}},
	} {
		if got := test.profile.SettingsBlocks(); !slices.Equal(got, test.want) {
			t.Errorf("%s: blocks = %#x, want %#x", test.profile.Name, got, test.want)
		}
	}
}

func TestSettingsReadsOneBlock(t *testing.T) {
	reader := &countingReader{}
	registers, err := NewSnapshotClientWithReader(reader, 2, SinglePhase).Settings(context.Background(), [2]int{0x012C, 0x015E})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reader.counts, []int{51}) || len(registers) != 51 || registers[0x0146] != 0x0146 {
		t.Errorf("reads of %v registers gave %d values, want one read of 51", reader.counts, len(registers))
	}
}

func TestFailedSettingsReadIsNotRepeated(t *testing.T) {
	block := [2]int{0x00C8, 0x012B}
	reader := &countingReader{fail: true}
	if _, err := NewSnapshotClientWithReader(reader, 5, SinglePhase).Settings(context.Background(), block); err == nil {
		t.Error("Settings() returned no error")
	}
	if len(reader.counts) != 1 || reader.closed != 1 {
		t.Errorf("%d reads and %d closes, want one of each", len(reader.counts), reader.closed)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewSnapshotClientWithReader(reader, 1, SinglePhase).Settings(ctx, block); !errors.Is(err, context.Canceled) || len(reader.counts) != 1 {
		t.Errorf("after cancellation: error %v and %d reads, want no further read", err, len(reader.counts))
	}
}
