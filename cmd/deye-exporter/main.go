package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"deye-exporter/internal/config"
	"deye-exporter/internal/deye"
	"deye-exporter/internal/exporter"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("deye exporter stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Parse(os.Args[1:])
	if err != nil {
		return err
	}

	signalContext, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancel(signalContext)
	defer cancel()

	// Only a Solarman logger has a serial and a status page; a Modbus TCP gateway needs
	// neither, and may not serve HTTP at all.
	loggerSerial := uint32(cfg.LoggerSerial)
	if cfg.Transport == deye.TransportSolarman && loggerSerial == 0 {
		discoveryContext, discoveryCancel := context.WithTimeout(ctx, cfg.RequestTimeout)
		statusURL := (&url.URL{
			Scheme: "http",
			Host:   net.JoinHostPort(cfg.InverterHost, "80"),
			Path:   "/status.html",
		}).String()
		loggerSerial, err = deye.DiscoverLoggerSerial(discoveryContext, statusURL, cfg.HTTPUser, cfg.HTTPPassword)
		discoveryCancel()
		if err != nil {
			return fmt.Errorf("discover logger serial: %w", err)
		}
		logger.Info("discovered logger serial from local status page", "serial", loggerSerial)
	}

	registry := prometheus.NewRegistry()
	registry.MustRegister(collectors.NewGoCollector())
	registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "deye_exporter_build_info",
		Help: "Build information for the Deye exporter.",
	}, []string{"version", "commit", "build_date"})
	registry.MustRegister(buildInfo)
	buildInfo.WithLabelValues(version, commit, buildDate).Set(1)

	// Identity first: register 0x0000, and where models share it the rating, choose the
	// profile, and no other register can be interpreted until it is known. A mismatched
	// profile reads every register successfully and publishes plausible nonsense, so
	// resolving here — whether the profile was auto-detected or forced — is what
	// separates an obvious misconfiguration from a silent one.
	address := net.JoinHostPort(cfg.InverterHost, strconv.Itoa(cfg.InverterPort))
	var reader deye.RegisterReader
	switch cfg.Transport {
	case deye.TransportModbusTCP:
		reader = deye.NewModbusTCPReader(address, cfg.RequestTimeout)
	default:
		reader = deye.NewReader(address, loggerSerial, cfg.RequestTimeout)
	}
	identityRegisters, err := deye.ReadIdentityRegisters(reader)
	if err != nil {
		_ = reader.Close()
		return err
	}
	profile, err := deye.ResolveProfile(cfg.Profile, identityRegisters)
	if err != nil {
		_ = reader.Close()
		return err
	}
	identity := profile.Identity(identityRegisters)
	pvStrings, err := deye.ParsePVStrings(cfg.PVStrings)
	if err == nil {
		profile, err = profile.WithPVStrings(pvStrings, identity.MPPTs)
	}
	if err != nil {
		_ = reader.Close()
		return err
	}
	ratingBounded := profile.MinRatedPowerW > 0 || profile.MaxRatedPowerW > 0
	if _, ok := profile.RatedPowerW(identityRegisters); !ok && ratingBounded {
		// Without a rating, models that share a device type but scale power differently
		// cannot be told apart, so the choice above fell back to a default.
		logger.Warn("inverter rating is unreadable; profile chosen without it, verify power readings",
			"profile", profile.Name)
	}

	metricsExporter := exporter.New(registry, exporter.Config{
		Profile:            profile,
		BatteryCapacityKWh: cfg.BatteryCapacityKWh,
		PollInterval:       cfg.PollInterval,
		ValidationDelay:    cfg.ValidationDelay,
		MetricExpiration:   cfg.MetricExpiration,
	})
	if err := metricsExporter.SetIdentity(registry, profile, identity); err != nil {
		_ = reader.Close()
		return err
	}
	firmware, err := profile.FirmwareVersions(identityRegisters)
	if err != nil {
		// Not a precondition for polling: the poll loop asks again, and until it succeeds
		// it withholds only the series whose scale depends on the version.
		logger.Warn("inverter firmware is unreadable at startup", "error", err)
	} else {
		metricsExporter.SetFirmware(firmware)
	}
	client := deye.NewSnapshotClientWithReader(reader, cfg.PollAttempts, profile).WithLogger(logger)
	defer client.Close()

	logger.Info("resolved inverter profile",
		"requested", cfg.Profile,
		"profile", profile.Name,
		"profile_description", profile.Description,
		"device_type", fmt.Sprintf("0x%04X", identity.DeviceType),
		"device_class", identity.DeviceClass,
		"rated_power_watts", identity.RatedPowerW,
		"phases", identity.Phases,
		"mppts", identity.MPPTs,
		"firmware", exporter.FormatFirmware(firmware),
		"metrics", len(profile.Metrics),
	)

	server := &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           metricsExporter.Handler(registry),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("starting HTTP server", "address", cfg.ListenAddress)
		if serveErr := server.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			serverErrors <- serveErr
		}
	}()
	go metricsExporter.RunPoller(ctx, client, cfg.PollInterval, logger)
	go metricsExporter.RunCleanup(ctx, 10*time.Second)

	logger.Info("starting Deye polling",
		"transport", cfg.Transport,
		"address", address,
		"poll_interval", cfg.PollInterval,
		"validation_delay", cfg.ValidationDelay,
		"metric_expiration", cfg.MetricExpiration,
		"version", version,
	)

	select {
	case <-ctx.Done():
	case serveErr := <-serverErrors:
		cancel()
		return fmt.Errorf("serve HTTP: %w", serveErr)
	}

	cancel()
	shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownContext); err != nil {
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}
	logger.Info("shutdown complete")
	return nil
}
