package deye

// ThreePhaseHV is the high-voltage three-phase hybrid map (SUN-*-SG01HP3 family).
//
// It shares its register layout with the low-voltage three-phase model but not its
// scaling: the community definition marks battery voltage, battery power and per-string
// PV power with variant-dependent scales, and this profile applies the high-voltage
// choice throughout. Applying the low-voltage scales to a high-voltage unit yields
// values that are individually plausible and collectively wrong by a factor of ten,
// which is exactly the failure this profile exists to avoid.
//
// Telemetry lives at 0x0202-0x02AB, while battery settings and live BMS limits use the
// lower register windows. The single-phase map's wider 0x003F-0x0117 window overlaps
// those settings, which is why the wrong profile reads round numbers and 0xFFFF fill
// rather than failing outright.
var ThreePhaseHV = Profile{
	Name:                "three-phase-hv",
	Description:         "high-voltage three-phase hybrid (SUN-*-SG01HP3 family)",
	DeviceTypes:         []uint16{0x0006, 0x0007, 0x0008, 0x0600, 0x0601},
	ExtendedIdentity:    true,
	RatedPowerRegisters: []int{0x0014, 0x0015},
	FirmwareRegisters:   threePhaseFirmwareRegisters,
	FirmwareScales:      threePhaseFirmwareScales,
	Metrics:             threePhaseHVMetrics,
	RegisterBlocks: [][2]int{
		{0x0062, 0x0092}, // the settings from 0x0079 on are optional
		{0x00D2, 0x00DD},
		{0x0202, 0x022E},
		{0x024A, 0x028D},
		{0x029B, 0x02AB},
	},
	OptionalRegisters: [][2]int{{0x0079, 0x0092}},
	Omissions:         threePhaseOmissions,
	Settings:          threePhaseSettings,
	SettingsArea:      threePhaseSettingsArea,
	LiveInSettings:    threePhaseLiveInSettings,
}

var threePhaseHVMetrics = []Metric{
	// Solar. Per-string power carries the high-voltage x10 scale. Four strings are
	// defined because the family supports up to four; a unit with fewer reports 0 for
	// the rest, and deye_inverter_info carries the real MPPT count.
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 10, 0, 0x02A0).labelled("string", "1"),
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 10, 0, 0x02A1).labelled("string", "2"),
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 10, 0, 0x02A2).labelled("string", "3"),
	avg("deye_pv_power", "PV string input power", "W", RuleUnsigned16, 10, 0, 0x02A3).labelled("string", "4"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x02A4).labelled("string", "1"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x02A6).labelled("string", "2"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x02A8).labelled("string", "3"),
	avg("deye_pv_voltage", "PV string voltage", "V", RuleUnsigned16, 0.1, 0, 0x02AA).labelled("string", "4"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x02A5).labelled("string", "1"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x02A7).labelled("string", "2"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x02A9).labelled("string", "3"),
	avg("deye_pv_current", "PV string current", "A", RuleUnsigned16, 0.1, 0, 0x02AB).labelled("string", "4"),
	latest("deye_daily_production", "Solar energy produced today", "kWh", RuleUnsigned16, 0.1, 0, 0x0211),
	latest("deye_total_production", "Total lifetime solar energy produced", "kWh", RuleUnsigned32, 0.1, 0, 0x0216, 0x0217),

	// Battery. Voltage uses the high-voltage x0.1 scale and power uses x10. The signed
	// current and power registers already use the exporter's common convention: negative
	// while charging and positive while discharging, so their signs must be preserved.
	avg("deye_battery_voltage", "Battery pack voltage", "V", RuleUnsigned16, 0.1, 0, 0x024B),
	avg("deye_battery_current", "Battery current; negative means charging", "A", RuleSigned16, 0.01, 0, 0x024F),
	avg("deye_battery_power", "Battery power; negative means charging", "W", RuleSigned16, 10, 0, 0x024E),
	avg("deye_battery_soc", "Battery state of charge", "%", RuleUnsigned16, 1, 0, 0x024C),
	avg("deye_battery_temperature", "Battery temperature", "degrees Celsius", RuleUnsigned16, 0.1, 1000, 0x024A),
	latest("deye_battery_capacity_ah", "Effective battery capacity reported by the inverter or BMS", "Ah", RuleUnsigned16, 1, 0, 0x0250),
	latest("deye_battery_configured_capacity_ah", "Battery capacity configured in the inverter", "Ah", RuleUnsigned16, 1, 0, 0x0066),
	latest("deye_battery_max_charge_current", "Maximum battery charge current configured in the inverter", "A", RuleUnsigned16, 1, 0, 0x006C),
	latest("deye_battery_max_discharge_current", "Maximum battery discharge current configured in the inverter", "A", RuleUnsigned16, 1, 0, 0x006D),
	latest("deye_battery_shutdown_soc", "Battery SOC at which off-grid inverter output shuts down", "%", RuleUnsigned16, 1, 0, 0x0073),
	latest("deye_battery_restart_soc", "Battery SOC at which inverter output restarts after shutdown", "%", RuleUnsigned16, 1, 0, 0x0074),
	latest("deye_battery_low_soc", "Low-battery SOC used by on-grid reserve behavior", "%", RuleUnsigned16, 1, 0, 0x0075),
	latest("deye_bms_charge_voltage_limit", "Battery charge voltage limit currently reported by the BMS", "V", RuleUnsigned16, 0.1, 0, 0x00D2),
	latest("deye_bms_discharge_voltage_limit", "Battery discharge voltage limit currently reported by the BMS; zero means unavailable", "V", RuleUnsigned16, 0.1, 0, 0x00D3),
	latest("deye_bms_allowed_charge_current", "Battery charge current currently allowed by the BMS", "A", RuleUnsigned16, 1, 0, 0x00D4),
	latest("deye_bms_allowed_discharge_current", "Battery discharge current currently allowed by the BMS", "A", RuleUnsigned16, 1, 0, 0x00D5),
	latest("deye_daily_battery_charge", "Energy charged into battery today", "kWh", RuleUnsigned16, 0.1, 0, 0x0202),
	latest("deye_daily_battery_discharge", "Energy discharged from battery today", "kWh", RuleUnsigned16, 0.1, 0, 0x0203),
	latest("deye_total_battery_charge", "Total lifetime energy charged into battery", "kWh", RuleUnsigned32, 0.1, 0, 0x0204, 0x0205),
	latest("deye_total_battery_discharge", "Total lifetime energy discharged from battery", "kWh", RuleUnsigned32, 0.1, 0, 0x0206, 0x0207),

	// Grid. Three phases here, against the single-phase map's split L1/L2.
	avg("deye_total_grid_power", "Net grid power; positive means importing", "W", RuleSigned16, 1, 0, 0x0271),
	bitLatest("deye_grid_connected", gridConnectedHelp, 0x0228, 2),
	avg("deye_grid_voltage", "Grid voltage", "V", RuleUnsigned16, 0.1, 0, 0x0256).labelled("phase", "l1"),
	avg("deye_grid_voltage", "Grid voltage", "V", RuleUnsigned16, 0.1, 0, 0x0257).labelled("phase", "l2"),
	avg("deye_grid_voltage", "Grid voltage", "V", RuleUnsigned16, 0.1, 0, 0x0258).labelled("phase", "l3"),
	avg("deye_grid_frequency", "Grid frequency", "Hz", RuleUnsigned16, 0.01, 0, 0x0261),
	avg("deye_internal_ct_power", "Internal CT sensor power", "W", RuleSigned16, 1, 0, 0x025C).labelled("phase", "l1"),
	avg("deye_internal_ct_power", "Internal CT sensor power", "W", RuleSigned16, 1, 0, 0x025D).labelled("phase", "l2"),
	avg("deye_internal_ct_power", "Internal CT sensor power", "W", RuleSigned16, 1, 0, 0x025E).labelled("phase", "l3"),
	avg("deye_external_ct_power", "External CT sensor power", "W", RuleSigned16, 1, 0, 0x0268).labelled("phase", "l1"),
	avg("deye_external_ct_power", "External CT sensor power", "W", RuleSigned16, 1, 0, 0x0269).labelled("phase", "l2"),
	avg("deye_external_ct_power", "External CT sensor power", "W", RuleSigned16, 1, 0, 0x026A).labelled("phase", "l3"),
	latest("deye_daily_energy_bought", "Energy imported from grid today", "kWh", RuleUnsigned16, 0.1, 0, 0x0208),
	latest("deye_daily_energy_sold", "Energy exported to grid today", "kWh", RuleUnsigned16, 0.1, 0, 0x0209),
	latest("deye_total_energy_bought", "Total lifetime energy imported from grid", "kWh", RuleUnsigned32, 0.1, 0, 0x020A, 0x020B),
	latest("deye_total_energy_sold", "Total lifetime energy exported to grid", "kWh", RuleUnsigned32, 0.1, 0, 0x020C, 0x020D),

	// Load.
	avg("deye_total_load_power", "Total house load power", "W", RuleUnsigned16, 1, 0, 0x028D),
	avg("deye_load_power", "House load power", "W", RuleUnsigned16, 1, 0, 0x028A).labelled("phase", "l1"),
	avg("deye_load_power", "House load power", "W", RuleUnsigned16, 1, 0, 0x028B).labelled("phase", "l2"),
	avg("deye_load_power", "House load power", "W", RuleUnsigned16, 1, 0, 0x028C).labelled("phase", "l3"),
	avg("deye_load_voltage", "Load output voltage", "V", RuleUnsigned16, 0.1, 0, 0x0284).labelled("phase", "l1"),
	avg("deye_load_voltage", "Load output voltage", "V", RuleUnsigned16, 0.1, 0, 0x0285).labelled("phase", "l2"),
	avg("deye_load_voltage", "Load output voltage", "V", RuleUnsigned16, 0.1, 0, 0x0286).labelled("phase", "l3"),
	latest("deye_daily_load_consumption", "Load energy consumed today", "kWh", RuleUnsigned16, 0.1, 0, 0x020E),
	latest("deye_total_load_consumption", "Total lifetime load energy consumed", "kWh", RuleUnsigned32, 0.1, 0, 0x020F, 0x0210),

	// Inverter.
	avg("deye_current", "Inverter output current", "A", RuleSigned16, 0.01, 0, 0x0276).labelled("phase", "l1"),
	avg("deye_current", "Inverter output current", "A", RuleSigned16, 0.01, 0, 0x0277).labelled("phase", "l2"),
	avg("deye_current", "Inverter output current", "A", RuleSigned16, 0.01, 0, 0x0278).labelled("phase", "l3"),
	avg("deye_inverter_power", "Inverter output power", "W", RuleSigned16, 1, 0, 0x0279).labelled("phase", "l1"),
	avg("deye_inverter_power", "Inverter output power", "W", RuleSigned16, 1, 0, 0x027A).labelled("phase", "l2"),
	avg("deye_inverter_power", "Inverter output power", "W", RuleSigned16, 1, 0, 0x027B).labelled("phase", "l3"),
	// The community definition omits the 1000 offset on these three, which would put a
	// warm heatsink at 146 C. The offset matches the single-phase map and observed reality.
	avg("deye_dc_temperature", "DC side heatsink temperature", "degrees Celsius", RuleSigned16, 0.1, 1000, 0x021C),
	avg("deye_ac_temperature", "AC side inverter heatsink temperature", "degrees Celsius", RuleSigned16, 0.1, 1000, 0x021D),

	// Generator port. Named for parity with the single-phase micro-inverter input so a
	// dashboard can treat "auxiliary source is delivering power" uniformly.
	avg("deye_micro_inverter_power", "Generator or micro-inverter input power", "W", RuleUnsigned32, 1, 0, 0x029B, 0x029F),
	avg("deye_smart_load_power", smartLoadHelp, "W", RuleUnsigned32, 1, 0, 0x029B, 0x029F).onlyWhen(threePhaseSmartLoad),
	latest("deye_daily_generator_production", "Generator energy produced today", "kWh", RuleUnsigned16, 0.1, 0, 0x0218),
	latest("deye_total_generator_production", "Total lifetime generator energy produced", "kWh", RuleUnsigned32, 0.1, 0, 0x0219, 0x021A),

	// Folds six fault registers into one 16-bit mask; see the single-phase catalog for
	// why the source register of a set bit is not recoverable.
	latest("deye_alert", "Inverter fault and alert bitmask", "", RuleBitwiseOR, 1, 0, 0x0229, 0x022A, 0x022B, 0x022C, 0x022D, 0x022E),
}
