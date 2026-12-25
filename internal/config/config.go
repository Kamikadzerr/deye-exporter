package config

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"deye-exporter/internal/deye"
)

const (
	defaultProfile        = deye.AutoProfile
	defaultTransport      = deye.TransportSolarman
	defaultPVStrings      = "auto"
	defaultListenAddress  = ":9105"
	defaultPollInterval   = 5 * time.Second
	defaultRequestTimeout = 8 * time.Second
	defaultPollAttempts   = 2
	defaultValidation     = 15 * time.Second
	defaultExpiration     = 45 * time.Second
)

type Config struct {
	InverterHost       string
	Profile            string
	Transport          string
	InverterPort       int
	LoggerSerial       uint
	BatteryCapacityKWh float64
	PVStrings          string
	HTTPUser           string
	HTTPPassword       string
	ListenAddress      string
	PollInterval       time.Duration
	RequestTimeout     time.Duration
	PollAttempts       int
	ValidationDelay    time.Duration
	MetricExpiration   time.Duration
}

func Parse(args []string) (Config, error) {
	var cfg Config
	var err error

	// Zero means "unset": the port then follows the transport (8899 or 502) once flags
	// are parsed, so -transport alone is enough to switch both.
	portDefault, err := envInt("DEYE_INVERTER_PORT", 0)
	if err != nil {
		return cfg, err
	}
	serialDefault, err := envUint("DEYE_LOGGER_SERIAL", 0)
	if err != nil {
		return cfg, err
	}
	capacityDefault, err := envFloat("DEYE_BATTERY_CAPACITY_KWH", 0)
	if err != nil {
		return cfg, err
	}
	pollDefault, err := envDuration("DEYE_POLL_INTERVAL", defaultPollInterval)
	if err != nil {
		return cfg, err
	}
	timeoutDefault, err := envDuration("DEYE_REQUEST_TIMEOUT", defaultRequestTimeout)
	if err != nil {
		return cfg, err
	}
	attemptsDefault, err := envInt("DEYE_POLL_ATTEMPTS", defaultPollAttempts)
	if err != nil {
		return cfg, err
	}
	validationDefault, err := envDuration("DEYE_VALIDATION_DELAY", defaultValidation)
	if err != nil {
		return cfg, err
	}
	expirationDefault, err := envDuration("DEYE_METRIC_EXPIRATION", defaultExpiration)
	if err != nil {
		return cfg, err
	}

	fs := flag.NewFlagSet("deye-exporter", flag.ContinueOnError)
	fs.StringVar(&cfg.InverterHost, "inverter-host", os.Getenv("DEYE_INVERTER_HOST"), "Solarman logger or Modbus TCP gateway host or IP (env DEYE_INVERTER_HOST)")
	fs.StringVar(&cfg.Profile, "profile", envString("DEYE_PROFILE", defaultProfile),
		fmt.Sprintf("inverter register profile: %q detects from the device, or force one of %s (env DEYE_PROFILE)",
			deye.AutoProfile, strings.Join(deye.ProfileNames(), ", ")))
	fs.StringVar(&cfg.Transport, "transport", envString("DEYE_TRANSPORT", defaultTransport),
		fmt.Sprintf("how to reach the inverter: %q for a Solarman V5 data logger, %q for a Modbus TCP gateway (env DEYE_TRANSPORT)",
			deye.TransportSolarman, deye.TransportModbusTCP))
	fs.IntVar(&cfg.InverterPort, "inverter-port", portDefault,
		fmt.Sprintf("inverter TCP port; zero selects the transport default, %d for %s and %d for %s (env DEYE_INVERTER_PORT)",
			deye.DefaultPort(deye.TransportSolarman), deye.TransportSolarman, deye.DefaultPort(deye.TransportModbusTCP), deye.TransportModbusTCP))
	fs.UintVar(&cfg.LoggerSerial, "logger-serial", serialDefault, "logger serial for the solarman transport; discover from status page when zero (env DEYE_LOGGER_SERIAL)")
	fs.Float64Var(&cfg.BatteryCapacityKWh, "battery-capacity-kwh", capacityDefault, "usable battery capacity for dashboard runtime estimates; zero disables the metric (env DEYE_BATTERY_CAPACITY_KWH)")
	fs.StringVar(&cfg.PVStrings, "pv-strings", envString("DEYE_PV_STRINGS", defaultPVStrings), "solar inputs with panels: auto, none, or a list such as 1,2 (env DEYE_PV_STRINGS)")
	fs.StringVar(&cfg.HTTPUser, "http-user", envString("DEYE_HTTP_USER", "admin"), "status-page username used for serial discovery (env DEYE_HTTP_USER)")
	fs.StringVar(&cfg.HTTPPassword, "http-password", envString("DEYE_HTTP_PASSWORD", "admin"), "status-page password used for serial discovery (env DEYE_HTTP_PASSWORD)")
	fs.StringVar(&cfg.ListenAddress, "web-listen-address", envString("DEYE_WEB_LISTEN_ADDRESS", defaultListenAddress), "HTTP listen address (env DEYE_WEB_LISTEN_ADDRESS)")
	fs.DurationVar(&cfg.PollInterval, "poll-interval", pollDefault, "inverter polling interval (env DEYE_POLL_INTERVAL)")
	fs.DurationVar(&cfg.RequestTimeout, "request-timeout", timeoutDefault, "per-request network timeout (env DEYE_REQUEST_TIMEOUT)")
	fs.IntVar(&cfg.PollAttempts, "poll-attempts", attemptsDefault, "complete snapshot attempts (env DEYE_POLL_ATTEMPTS)")
	fs.DurationVar(&cfg.ValidationDelay, "validation-delay", validationDefault, "buffer validation window (env DEYE_VALIDATION_DELAY)")
	fs.DurationVar(&cfg.MetricExpiration, "metric-expiration", expirationDefault, "full stale-series expiration (env DEYE_METRIC_EXPIRATION)")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if cfg.InverterPort == 0 {
		cfg.InverterPort = deye.DefaultPort(cfg.Transport)
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.InverterHost == "" {
		return errors.New("missing inverter host: set -inverter-host or DEYE_INVERTER_HOST")
	}
	switch c.Transport {
	case deye.TransportSolarman, deye.TransportModbusTCP:
	default:
		return fmt.Errorf("transport must be %q or %q, got %q", deye.TransportSolarman, deye.TransportModbusTCP, c.Transport)
	}
	if c.Profile != deye.AutoProfile {
		if _, err := deye.ProfileByName(c.Profile); err != nil {
			return err
		}
	}
	if c.InverterPort < 1 || c.InverterPort > 65535 {
		return fmt.Errorf("inverter port must be between 1 and 65535, got %d", c.InverterPort)
	}
	if c.LoggerSerial > uint(^uint32(0)) {
		return fmt.Errorf("logger serial must fit uint32, got %d", c.LoggerSerial)
	}
	if c.BatteryCapacityKWh < 0 || math.IsNaN(c.BatteryCapacityKWh) || math.IsInf(c.BatteryCapacityKWh, 0) {
		return fmt.Errorf("battery capacity must be a finite non-negative number, got %v", c.BatteryCapacityKWh)
	}
	if _, err := deye.ParsePVStrings(c.PVStrings); err != nil {
		return err
	}
	if c.ListenAddress == "" {
		return errors.New("web listen address must not be empty")
	}
	if c.PollInterval <= 0 {
		return errors.New("poll interval must be positive")
	}
	if c.RequestTimeout <= 0 {
		return errors.New("request timeout must be positive")
	}
	if c.PollAttempts < 1 {
		return errors.New("poll attempts must be at least 1")
	}
	if c.ValidationDelay < c.PollInterval {
		return fmt.Errorf("validation delay %s must be at least poll interval %s", c.ValidationDelay, c.PollInterval)
	}
	if c.MetricExpiration <= 2*c.ValidationDelay {
		return fmt.Errorf("metric expiration %s must exceed twice the validation delay %s", c.MetricExpiration, c.ValidationDelay)
	}
	return nil
}

func envString(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback
	}
	return value
}

func envInt(key string, fallback int) (int, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s=%q: %w", key, value, err)
	}
	return parsed, nil
}

func envUint(key string, fallback uint) (uint, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid %s=%q: %w", key, value, err)
	}
	return uint(parsed), nil
}

func envFloat(key string, fallback float64) (float64, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s=%q: %w", key, value, err)
	}
	return parsed, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s=%q: %w", key, value, err)
	}
	return parsed, nil
}
