package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseDefaultsAndEnvironment(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	t.Setenv("DEYE_LOGGER_SERIAL", "1234567890")
	t.Setenv("DEYE_BATTERY_CAPACITY_KWH", "40.96")
	cfg, err := Parse(nil)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Transport != "solarman" || cfg.InverterPort != 8899 || cfg.ListenAddress != ":9105" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.PollInterval != 5*time.Second || cfg.ValidationDelay != 15*time.Second || cfg.MetricExpiration != 45*time.Second {
		t.Fatalf("unexpected timing defaults: %+v", cfg)
	}
	if cfg.LoggerSerial != 1234567890 {
		t.Fatalf("LoggerSerial = %d", cfg.LoggerSerial)
	}
	if cfg.BatteryCapacityKWh != 40.96 {
		t.Fatalf("BatteryCapacityKWh = %v", cfg.BatteryCapacityKWh)
	}
}

// Selecting the Modbus TCP transport moves the default port to 502 on its own; an
// explicit port, from the flag or the environment, still wins.
func TestParseTransportSelectsDefaultPort(t *testing.T) {
	tests := []struct {
		name      string
		transport string
		portEnv   string
		args      []string
		wantPort  int
	}{
		{name: "solarman default", transport: "", wantPort: 8899},
		{name: "modbus tcp default", transport: "modbus-tcp", wantPort: 502},
		{name: "modbus tcp from flag", args: []string{"-transport=modbus-tcp"}, wantPort: 502},
		{name: "explicit flag port wins", transport: "modbus-tcp", args: []string{"-inverter-port=1502"}, wantPort: 1502},
		{name: "explicit env port wins", transport: "modbus-tcp", portEnv: "1503", wantPort: 1503},
		{name: "empty env port is unset", transport: "modbus-tcp", portEnv: "", wantPort: 502},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
			t.Setenv("DEYE_TRANSPORT", test.transport)
			t.Setenv("DEYE_INVERTER_PORT", test.portEnv)
			cfg, err := Parse(test.args)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if cfg.InverterPort != test.wantPort {
				t.Fatalf("InverterPort = %d, want %d", cfg.InverterPort, test.wantPort)
			}
		})
	}
}

func TestParseRejectsUnknownTransport(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	_, err := Parse([]string{"-transport=modbus-rtu"})
	if err == nil || !strings.Contains(err.Error(), "transport must be") {
		t.Fatalf("Parse() error = %v, want transport validation error", err)
	}
}

func TestParseRejectsUnsafeTiming(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	_, err := Parse([]string{"-validation-delay=15s", "-metric-expiration=30s"})
	if err == nil || !strings.Contains(err.Error(), "must exceed") {
		t.Fatalf("Parse() error = %v, want expiration validation error", err)
	}
}

// A set-but-empty variable must fall back to the default, matching how the numeric and
// duration helpers behave. Compose expands `${DEYE_HTTP_USER:-admin}` to an empty string
// when .env carries a bare `DEYE_HTTP_USER=`, so returning "" here would silently strip
// the status-page credentials and hard-fail the listen address.
func TestParseTreatsEmptyEnvironmentAsUnset(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	t.Setenv("DEYE_HTTP_USER", "")
	t.Setenv("DEYE_HTTP_PASSWORD", "")
	t.Setenv("DEYE_WEB_LISTEN_ADDRESS", "")
	t.Setenv("DEYE_POLL_INTERVAL", "")
	cfg, err := Parse(nil)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.HTTPUser != "admin" || cfg.HTTPPassword != "admin" {
		t.Fatalf("credentials = %q/%q, want admin/admin", cfg.HTTPUser, cfg.HTTPPassword)
	}
	if cfg.ListenAddress != ":9105" {
		t.Fatalf("ListenAddress = %q, want :9105", cfg.ListenAddress)
	}
	if cfg.PollInterval != 5*time.Second {
		t.Fatalf("PollInterval = %v, want 5s", cfg.PollInterval)
	}
}

func TestParseRejectsValidationDelayBelowPollInterval(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	_, err := Parse([]string{"-poll-interval=30s", "-validation-delay=10s", "-metric-expiration=5m"})
	if err == nil || !strings.Contains(err.Error(), "must be at least poll interval") {
		t.Fatalf("Parse() error = %v, want validation delay error", err)
	}
}

func TestParseRejectsPortOutOfRange(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	_, err := Parse([]string{"-inverter-port=70000"})
	if err == nil || !strings.Contains(err.Error(), "inverter port must be between") {
		t.Fatalf("Parse() error = %v, want port range error", err)
	}
}

func TestParseRequiresHost(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "")
	_, err := Parse(nil)
	if err == nil || !strings.Contains(err.Error(), "missing inverter host") {
		t.Fatalf("Parse() error = %v, want missing host", err)
	}
}

func TestParseRejectsNegativeBatteryCapacity(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	_, err := Parse([]string{"-battery-capacity-kwh=-1"})
	if err == nil || !strings.Contains(err.Error(), "battery capacity must be") {
		t.Fatalf("Parse() error = %v, want battery capacity validation error", err)
	}
}

func TestParsePVStringsOption(t *testing.T) {
	t.Setenv("DEYE_INVERTER_HOST", "192.0.2.10")
	if cfg, err := Parse(nil); err != nil || cfg.PVStrings != "auto" {
		t.Errorf("default = %q, %v, want auto", cfg.PVStrings, err)
	}
	t.Setenv("DEYE_PV_STRINGS", "none")
	if cfg, err := Parse(nil); err != nil || cfg.PVStrings != "none" {
		t.Errorf("from the environment = %q, %v, want none", cfg.PVStrings, err)
	}
	if cfg, err := Parse([]string{"-pv-strings=1,2"}); err != nil || cfg.PVStrings != "1,2" {
		t.Errorf("from the flag = %q, %v, want 1,2", cfg.PVStrings, err)
	}
	if _, err := Parse([]string{"-pv-strings=0"}); err == nil || !strings.Contains(err.Error(), "pv strings") {
		t.Errorf("Parse(-pv-strings=0) error = %v, want a pv strings error", err)
	}
}
