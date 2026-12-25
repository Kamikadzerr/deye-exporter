package deye

import "testing"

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
