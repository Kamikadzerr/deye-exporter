package exporter

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"deye-exporter/internal/deye"
	"github.com/prometheus/client_golang/prometheus"
)

// settingsFixture polls a single-phase unit every five seconds.
type settingsFixture struct {
	t        *testing.T
	exporter *Exporter
	registry *prometheus.Registry
	clock    *fakeClock
	source   *inverterFake
	log      *bytes.Buffer
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	exporter, registry, clock, source := firmwareFixture(t)
	for address, value := range map[int]uint16{
		0x0036: 1, 0x00C8: 1, 0x00D5: 1, 0x00EB: 0, 0x00F4: 1, 0x00F7: 0, 0x00F8: 0x00FF, 0x011E: 0, 0x0097: 0, 0x009B: 0, 0x0146: 0x2600,
	} {
		source.snapshot[address] = value
	}
	return &settingsFixture{t: t, exporter: exporter, registry: registry, clock: clock, source: source, log: &bytes.Buffer{}}
}

func (f *settingsFixture) poll() {
	f.t.Helper()
	f.clock.current = f.clock.current.Add(5 * time.Second)
	_ = f.exporter.Poll(context.Background(), f.source, slog.New(slog.NewTextHandler(f.log, nil)))
	f.exporter.Publish()
}

// labels gathers a metric and returns value label by key label.
func (f *settingsFixture) labels(name, key, value string) map[string]string {
	f.t.Helper()
	families, err := f.registry.Gather()
	if err != nil {
		f.t.Fatal(err)
	}
	found := make(map[string]string)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.Metric {
			labels := make(map[string]string)
			for _, label := range metric.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if previous, exists := found[labels[key]]; exists {
				f.t.Errorf("%s %s has two series, %s and %s", name, labels[key], previous, labels[value])
			}
			found[labels[key]] = labels[value]
		}
	}
	return found
}

func (f *settingsFixture) settings() map[string]string {
	return f.labels("deye_inverter_setting_info", "setting", "value")
}

func TestSettingIsPublishedAfterTwoEqualSnapshots(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	if got := fixture.settings(); len(got) != 0 {
		t.Errorf("after one snapshot: %v, want nothing yet", got)
	}
	fixture.poll()
	want := map[string]string{
		"grid_type": "single_phase", "power_step": "1w", "battery_type": "lithium", "battery_control": "percentage",
		"generator_port": "generator", "work_mode": "zero_export_to_load", "solar_sell": "off", "time_of_use": "on", "external_meter": "off",
	}
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
	if strings.Contains(fixture.log.String(), "setting changed") {
		t.Errorf("the first values were logged as a change:\n%s", fixture.log)
	}

	fixture.source.snapshot[0x00EB] = 1
	fixture.poll()
	if got := fixture.settings()["generator_port"]; got != "generator" {
		t.Errorf("generator_port = %q after one snapshot, want the confirmed generator", got)
	}
	fixture.poll()
	want["generator_port"] = "smart_load"
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
	fixture.poll()
	log := fixture.log.String()
	if strings.Count(log, "setting changed") != 1 || !strings.Contains(log, "setting=generator_port previous=generator current=smart_load") {
		t.Errorf("want one log line with the setting and both values, got:\n%s", log)
	}
}

// An inverter that restarts can answer once with zeros.
func TestOneOddSnapshotIsNotASettingsChange(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	fixture.poll()
	want := fixture.settings()
	usual := fixture.source.snapshot
	odd := maps.Clone(usual)
	for _, setting := range deye.SinglePhase.Settings {
		odd[int(setting.Register)] = 0
	}
	for _, snapshot := range []map[int]uint16{odd, usual, odd, usual} {
		fixture.source.snapshot = snapshot
		fixture.poll()
		if got := fixture.settings(); !maps.Equal(got, want) {
			t.Fatalf("settings = %v, want %v", got, want)
		}
	}
	if strings.Contains(fixture.log.String(), "setting changed") {
		t.Errorf("a single odd snapshot was logged as a change:\n%s", fixture.log)
	}
}

func TestAMissingSettingKeepsItsLastValue(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.poll()
	fixture.poll()
	want := fixture.settings()
	delete(fixture.source.snapshot, 0x011E)
	fixture.poll()
	fixture.poll()
	if got := fixture.settings(); !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
}

// watchFixture is a unit whose firmware is known, so that every poll is free to read settings.
func watchFixture(t *testing.T) *settingsFixture {
	t.Helper()
	fixture := newSettingsFixture(t)
	fixture.exporter.SetFirmware(map[string]uint16{"control_board": 0x6027, "comm_board": 0xC371})
	fixture.source.settings = make(map[int]uint16)
	for _, address := range deye.SinglePhase.WatchedRegisters() {
		fixture.source.settings[address] = 60
	}
	fixture.source.settings[0x0146] = 9728
	return fixture
}

func (f *settingsFixture) register(address string) float64 {
	f.t.Helper()
	value, ok := labelledValue(f.t, f.registry, "deye_inverter_setting_register", address)
	if !ok {
		return -1
	}
	return value
}

// pollFor polls until the given time has passed and returns how often the settings were read.
func (f *settingsFixture) pollFor(duration time.Duration) int {
	f.t.Helper()
	before := f.source.settingsReads
	for end := f.clock.current.Add(duration); f.clock.current.Before(end); {
		f.poll()
	}
	return f.source.settingsReads - before
}

func TestSettingsAreaIsReadEveryFiveMinutes(t *testing.T) {
	fixture := watchFixture(t)
	for range 11 * 12 { // 11 minutes
		before := fixture.source.settingsReads
		fixture.poll()
		if fixture.source.settingsReads > before+1 {
			t.Fatal("one poll read more than one block")
		}
	}
	// Two blocks, each read twice at the start and once per interval after that.
	if reads := fixture.source.settingsReads; reads != 8 {
		t.Errorf("%d reads in 11 minutes, want 8", reads)
	}
	if got := fixture.register("0x0146"); got != 9728 {
		t.Errorf("0x0146 = %v, want 9728", got)
	}
	if count := len(fixture.labels("deye_inverter_setting_register", "register", "register")); count != 139 {
		t.Errorf("%d registers published, want 139", count)
	}
	if strings.Contains(fixture.log.String(), "register changed") {
		t.Errorf("the first values were logged as changes:\n%s", fixture.log)
	}
}

func TestRegisterChangeNeedsASecondRead(t *testing.T) {
	fixture := watchFixture(t)
	fixture.pollFor(time.Minute)
	fixture.source.settings[0x0146], fixture.source.settings[0x00E6] = 9729, 80
	reads := fixture.source.settingsReads
	for fixture.source.settingsReads == reads { // the first block, which holds 0x00E6
		fixture.poll()
	}
	if got := fixture.register("0x00E6"); got != 60 {
		t.Errorf("0x00E6 = %v after one read, want the confirmed 60", got)
	}
	fixture.poll()
	if got := fixture.register("0x00E6"); got != 80 {
		t.Errorf("0x00E6 = %v after the confirming read, want 80", got)
	}
	fixture.pollFor(6 * time.Minute)
	if got := fixture.register("0x0146"); got != 9729 {
		t.Errorf("0x0146 = %v, want 9729", got)
	}
	log := fixture.log.String()
	for _, want := range []string{
		"register=0x0146 setting=external_meter previous=9728 current=9729",
		`register=0x00E6 setting="" previous=60 current=80`,
	} {
		if strings.Count(log, want) != 1 {
			t.Errorf("want one log line with %q, got:\n%s", want, log)
		}
	}

	fixture.source.oddRead = map[int]uint16{0x0146: 0}
	fixture.pollFor(11 * time.Minute)
	if len(fixture.source.oddRead) != 0 {
		t.Fatal("the odd value was never read")
	}
	if got := fixture.register("0x0146"); got != 9729 || strings.Count(fixture.log.String(), "register changed") != 2 {
		t.Errorf("0x0146 = %v after one odd read, want 9729 and no further change:\n%s", got, fixture.log)
	}
}

func TestARestlessRegisterDoesNotCauseMoreReads(t *testing.T) {
	fixture := watchFixture(t)
	fixture.pollFor(time.Minute)
	fixture.source.settings[0x00E6]++
	before := fixture.source.settingsReads
	for range 20 * 12 { // 20 minutes
		reads := fixture.source.settingsReads
		fixture.poll()
		if fixture.source.settingsReads != reads {
			fixture.source.settings[0x00E6]++
		}
	}
	// Four intervals: its own block is read twice in each, the other block once.
	if reads := fixture.source.settingsReads - before; reads != 12 {
		t.Errorf("%d reads in 20 minutes, want 12", reads)
	}
	if got := fixture.register("0x00E6"); got != 60 {
		t.Errorf("0x00E6 = %v, want the last confirmed 60", got)
	}
}

// Slow loggers time out now and then. One lost read must not cost the whole interval.
func TestAFailedSettingsReadIsTriedOnTheNextPoll(t *testing.T) {
	fixture := watchFixture(t)
	fixture.source.failReads = 2
	fixture.pollFor(30 * time.Second)
	if got := fixture.register("0x0146"); got != 9728 {
		t.Errorf("0x0146 = %v after two failed reads and four good ones, want 9728", got)
	}
	if strings.Contains(fixture.log.String(), "WARN") {
		t.Errorf("a read that worked on a later poll was reported:\n%s", fixture.log)
	}
}

func TestFailedSettingsReadLeavesThePollAlone(t *testing.T) {
	fixture := watchFixture(t)
	fixture.pollFor(time.Minute)
	seriesBefore, _ := fixture.registry.Gather()
	readAt, _ := gatheredValue(t, fixture.registry, "deye_inverter_settings_last_read_timestamp_seconds")
	if readAt < 1_800_000_000 {
		t.Fatalf("last settings read = %v, want the time of the read", readAt)
	}
	fixture.source.settingsErr = context.DeadlineExceeded
	before := fixture.source.settingsReads
	for range 10 * 12 { // 10 minutes
		fixture.poll()
		if up, _ := gatheredValue(t, fixture.registry, "deye_up"); up != 1 {
			t.Fatalf("deye_up = %v after a failed settings read, want 1", up)
		}
	}
	// Two blocks and two rounds: three tries for each block at first, one in the next round.
	if reads := fixture.source.settingsReads - before; reads != 8 {
		t.Errorf("%d reads in 10 minutes of failures, want 8", reads)
	}
	if warnings := strings.Count(fixture.log.String(), "level=WARN"); warnings != 2 {
		t.Errorf("%d warnings, want one per block:\n%s", warnings, fixture.log)
	}
	if failed := labeledCounter(t, fixture.registry, "deye_exporter_polls_total", "error"); failed != 0 {
		t.Errorf("%v failed polls, want none", failed)
	}
	seriesAfter, _ := fixture.registry.Gather()
	if len(seriesAfter) != len(seriesBefore) {
		t.Errorf("%d metrics after the failures, %d before", len(seriesAfter), len(seriesBefore))
	}
	if got := fixture.register("0x0146"); got != 9728 {
		t.Errorf("0x0146 = %v, want the last known 9728", got)
	}
	if later, _ := gatheredValue(t, fixture.registry, "deye_inverter_settings_last_read_timestamp_seconds"); later != readAt {
		t.Errorf("the time of the last read moved from %v to %v without a read", readAt, later)
	}
}

func TestSettingsAndFirmwareAreNotReadInTheSamePoll(t *testing.T) {
	fixture := newSettingsFixture(t) // firmware unknown: the first poll reads it
	fixture.source.settings = map[int]uint16{0x0146: 9728}
	for range 200 {
		identity, settings := fixture.source.identityReads, fixture.source.settingsReads
		fixture.poll()
		if fixture.source.identityReads != identity && fixture.source.settingsReads != settings {
			t.Fatal("one poll read both")
		}
	}
	if fixture.source.identityReads < 3 || fixture.source.settingsReads < 4 {
		t.Errorf("%d firmware and %d settings reads in 1000 seconds, want both to go on", fixture.source.identityReads, fixture.source.settingsReads)
	}
}

// An inverter that reports no valid firmware is asked for it on every poll.
func TestFirmwareTroubleDoesNotBlockTheSettings(t *testing.T) {
	fixture := newSettingsFixture(t)
	fixture.source.settings = map[int]uint16{0x0146: 9728}
	fixture.source.identityErr = context.DeadlineExceeded
	fixture.pollFor(time.Minute)
	if got := fixture.register("0x0146"); got != 9728 {
		t.Errorf("0x0146 = %v, want 9728 although the firmware is never read", got)
	}
}

// An inverter that restarts answers with zeros now and then, with failed polls in between.
func TestValuesOnBothSidesOfAnOutageAreNotAConfirmation(t *testing.T) {
	fixture := watchFixture(t)
	fixture.pollFor(time.Minute)
	settings := fixture.settings()
	usual := fixture.source.snapshot
	zeros := maps.Clone(usual)
	for _, setting := range deye.SinglePhase.Settings {
		zeros[int(setting.Register)] = 0
	}
	for range 3 {
		fixture.source.snapshot = zeros
		fixture.poll()
		fixture.source.snapshotErr = errors.New("restarting")
		fixture.poll()
		fixture.poll()
		fixture.source.snapshotErr = nil
	}
	fixture.source.snapshot = usual
	fixture.poll()
	if got := fixture.settings(); !maps.Equal(got, settings) {
		t.Errorf("settings = %v, want the unchanged %v", got, settings)
	}
	if strings.Contains(fixture.log.String(), "setting changed") {
		t.Errorf("answers during a restart were logged as changes:\n%s", fixture.log)
	}
}

func TestRegistersOnBothSidesOfAnOutageAreNotAConfirmation(t *testing.T) {
	fixture := watchFixture(t)
	fixture.pollFor(time.Minute)
	usual := fixture.source.settings
	zeros := make(map[int]uint16)
	for address := range usual {
		zeros[address] = 0
	}
	fixture.source.settings = zeros
	for reads := fixture.source.settingsReads; fixture.source.settingsReads == reads; {
		fixture.poll()
	}
	fixture.source.snapshotErr = errors.New("restarting")
	fixture.poll()
	fixture.source.snapshotErr = nil
	for reads := fixture.source.settingsReads; fixture.source.settingsReads == reads; {
		fixture.poll() // the first settings read after the outage gives zeros once more
	}
	fixture.source.settings = usual
	fixture.pollFor(6 * time.Minute)
	if got := fixture.register("0x00E6"); got != 60 {
		t.Errorf("0x00E6 = %v, want 60", got)
	}
	if strings.Contains(fixture.log.String(), "register changed") {
		t.Errorf("answers during a restart were logged as changes:\n%s", fixture.log)
	}
}

// Models differ in how far their settings reach.
func TestOneUnansweredBlockDoesNotStopTheOthers(t *testing.T) {
	fixture := watchFixture(t)
	fixture.source.missingBlock = 0x00C8
	fixture.pollFor(time.Minute)
	if got := fixture.register("0x0146"); got != 9728 {
		t.Errorf("0x0146 = %v, want 9728 from the second block", got)
	}
	if read, _ := gatheredValue(t, fixture.registry, "deye_inverter_settings_last_read_timestamp_seconds"); read == 0 {
		t.Error("no time of the last read although every block that answers was read")
	}
	before := fixture.source.missingReads
	fixture.pollFor(time.Hour)
	if reads := fixture.source.missingReads - before; reads > 12 {
		t.Errorf("the block that never answers was read %d times in an hour, want once per interval", reads)
	}
	if warnings := strings.Count(fixture.log.String(), "level=WARN"); warnings != 1 {
		t.Errorf("%d warnings about a block that never answers, want 1:\n%s", warnings, fixture.log)
	}

	fixture.source.missingBlock = 0
	fixture.pollFor(6 * time.Minute)
	if got := fixture.register("0x00E6"); got != 60 {
		t.Errorf("0x00E6 = %v once the block answers, want 60", got)
	}
}

func TestOmissionsAreLoggedWhenTheyStartAndEnd(t *testing.T) {
	fixture := newSettingsFixture(t)
	const reason = "the generator port feeds a load"
	count := func(message string) int {
		found := 0
		for line := range strings.Lines(fixture.log.String()) {
			if strings.Contains(line, message) && strings.Contains(line, reason) {
				found++
			}
		}
		return found
	}
	fixture.poll()
	if count("leaving out metrics") != 0 {
		t.Errorf("logged a rule that does not hold:\n%s", fixture.log)
	}
	if !strings.Contains(fixture.log.String(), "one live wire") {
		t.Errorf("the rule that holds from the start was not logged:\n%s", fixture.log)
	}
	fixture.source.snapshot[0x00EB] = 1
	for range 5 {
		fixture.poll()
	}
	if started, ended := count("leaving out metrics"), count("publishing metrics again"); started != 1 || ended != 0 {
		t.Errorf("%d starts and %d ends logged, want 1 and 0:\n%s", started, ended, fixture.log)
	}
	fixture.source.snapshot[0x00EB] = 0
	for range 5 {
		fixture.poll()
	}
	if started, ended := count("leaving out metrics"), count("publishing metrics again"); started != 1 || ended != 1 {
		t.Errorf("%d starts and %d ends logged, want 1 and 1:\n%s", started, ended, fixture.log)
	}
}
