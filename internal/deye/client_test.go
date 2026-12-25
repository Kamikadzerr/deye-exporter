package deye

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeReader struct {
	calls      int
	closeCalls int
	failFirst  bool
}

func (r *fakeReader) Read(start, count int) (map[int]uint16, error) {
	r.calls++
	if r.failFirst && r.calls == 1 {
		return nil, errors.New("temporary failure")
	}
	values := make(map[int]uint16, count)
	for offset := 0; offset < count; offset++ {
		values[start+offset] = uint16(start + offset)
	}
	return values, nil
}

func (r *fakeReader) Close() error {
	r.closeCalls++
	return nil
}

func TestSnapshotReadsExpectedChunks(t *testing.T) {
	reader := &fakeReader{}
	client := NewSnapshotClientWithReader(reader, 1, SinglePhase)
	registers, err := client.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if reader.calls != 4 {
		t.Fatalf("Read calls = %d, want 4", reader.calls)
	}
	for _, address := range []int{0x0036, 0x0070, 0x0096, 0x00F9, 0x00FA, 0x011E, 0x0138, 0x0146} {
		if _, ok := registers[address]; !ok {
			t.Errorf("snapshot missing register 0x%04X", address)
		}
	}
}

func TestSnapshotRetriesWholeRead(t *testing.T) {
	reader := &fakeReader{failFirst: true}
	client := NewSnapshotClientWithReader(reader, 2, SinglePhase)
	if _, err := client.Snapshot(context.Background()); err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if reader.calls != 5 {
		t.Fatalf("Read calls = %d, want 5 (one failed plus four retried blocks)", reader.calls)
	}
	if reader.closeCalls != 1 {
		t.Fatalf("Close calls = %d, want 1", reader.closeCalls)
	}
}

type shortReader struct{}

func (shortReader) Read(start, count int) (map[int]uint16, error) {
	return map[int]uint16{start: 1}, nil
}
func (shortReader) Close() error { return nil }

func TestSnapshotRejectsShortRead(t *testing.T) {
	client := NewSnapshotClientWithReader(shortReader{}, 1, SinglePhase)
	_, err := client.Snapshot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "received 1 values") {
		t.Fatalf("Snapshot() error = %v, want short read error", err)
	}
}

// partialReader answers like an inverter that does not have some registers, or, while down, like
// one that cannot be reached at all.
type partialReader struct {
	missing [][2]int
	down    bool
	// lost says which reads get no answer, one character per read that starts at the register: x
	// is lost, anything else is answered. Reads after the last character are answered.
	lost map[int]string
	// requests lists start and count of every read.
	requests [][2]int
}

func (r *partialReader) Read(start, count int) (map[int]uint16, error) {
	r.requests = append(r.requests, [2]int{start, count})
	if r.down {
		return nil, errors.New("timeout")
	}
	if pattern := r.lost[start]; pattern != "" {
		r.lost[start] = pattern[1:]
		if pattern[0] == 'x' {
			return nil, errors.New("timeout")
		}
	}
	for _, missing := range r.missing {
		if start <= missing[1] && start+count-1 >= missing[0] {
			return nil, errors.New("illegal data address")
		}
	}
	values := make(map[int]uint16, count)
	for address := start; address < start+count; address++ {
		values[address] = 1
	}
	return values, nil
}

func (r *partialReader) Close() error { return nil }

// optionalFixture polls every five seconds on a clock of its own.
func optionalFixture(reader RegisterReader) (poll func() (map[int]uint16, error), log *bytes.Buffer) {
	log = &bytes.Buffer{}
	clock := time.Unix(1_800_000_000, 0)
	client := NewSnapshotClientWithReader(reader, 2, SinglePhase).WithLogger(slog.New(slog.NewTextHandler(log, nil)))
	client.now = func() time.Time { return clock }
	return func() (map[int]uint16, error) {
		clock = clock.Add(5 * time.Second)
		return client.Snapshot(context.Background())
	}, log
}

func has(registers map[int]uint16, address int) bool {
	_, ok := registers[address]
	return ok
}

func TestSnapshotGoesOnWithoutOptionalRegisters(t *testing.T) {
	poll, log := optionalFixture(&partialReader{missing: [][2]int{{0x0118, 0x011E}}})
	for number := 1; number <= 3; number++ {
		if _, err := poll(); err == nil {
			t.Fatalf("poll %d succeeded; three failures should come before giving up the registers", number)
		}
	}
	for number := 4; number <= 14; number++ {
		registers, err := poll()
		if err != nil {
			t.Fatalf("poll %d: %v", number, err)
		}
		if !has(registers, 0x0117) || has(registers, 0x011E) {
			t.Fatalf("poll %d: 0x0117 read = %v, 0x011E read = %v, want only the first", number, has(registers, 0x0117), has(registers, 0x011E))
		}
	}
	if warnings := strings.Count(log.String(), "level=WARN"); warnings != 1 {
		t.Errorf("%d warnings, want 1:\n%s", warnings, log)
	}
}

func TestSnapshotTriesOptionalRegistersAgain(t *testing.T) {
	reader := &partialReader{missing: [][2]int{{0x0118, 0x011E}}}
	poll, _ := optionalFixture(reader)
	for range 4 {
		_, _ = poll()
	}
	reader.missing = nil
	// Poll 3 gave the registers up; the next try is 60 polls, five minutes, after it.
	for number := 5; number <= 62; number++ {
		if registers, err := poll(); err != nil || has(registers, 0x011E) {
			t.Fatalf("poll %d: error %v, 0x011E read = %v, want no try before five minutes", number, err, has(registers, 0x011E))
		}
	}
	for number := 63; number <= 65; number++ {
		if registers, err := poll(); err != nil || !has(registers, 0x011E) {
			t.Fatalf("poll %d: error %v, 0x011E read = %v, want it back for good", number, err, has(registers, 0x011E))
		}
	}
}

// The optional registers hold the power step. Dropping them in a short outage would decode the
// next values at the wrong scale.
func TestAnsweredOptionalRegistersAreNeverDropped(t *testing.T) {
	reader := &partialReader{}
	poll, _ := optionalFixture(reader)
	if _, err := poll(); err != nil {
		t.Fatal(err)
	}
	reader.missing = [][2]int{{0x0036, 0x003E}}
	for number := 1; number <= 20; number++ {
		if _, err := poll(); err == nil {
			t.Fatalf("poll %d went on without registers this inverter has answered", number)
		}
	}
}

func TestAnOutageIsNotAMissingRegister(t *testing.T) {
	reader := &partialReader{down: true}
	poll, log := optionalFixture(reader)
	for range 20 {
		if _, err := poll(); err == nil {
			t.Fatal("poll succeeded during the outage")
		}
	}
	reader.down = false
	registers, err := poll()
	if err != nil || !has(registers, 0x0036) || !has(registers, 0x011E) {
		t.Fatalf("first poll after the outage: error %v, power step read = %v, grid type read = %v", err, has(registers, 0x0036), has(registers, 0x011E))
	}
	if strings.Contains(log.String(), "WARN") {
		t.Errorf("the outage was reported as missing registers:\n%s", log)
	}
}

func TestOptionalRegistersHoldNoMetric(t *testing.T) {
	for _, profile := range profiles {
		for _, optional := range profile.OptionalRegisters {
			for _, metric := range profile.Metrics {
				for _, address := range metric.Registers {
					if int(address) >= optional[0] && int(address) <= optional[1] {
						t.Errorf("%s: %s reads 0x%04X, which is optional", profile.Name, metric.Name, address)
					}
				}
			}
		}
	}
	if len(SinglePhase.OptionalRegisters) == 0 || len(SinglePhase12To16K.OptionalRegisters) == 0 {
		t.Error("a single-phase profile has no optional registers")
	}
}

func TestBlocksWithout(t *testing.T) {
	got := blocksWithout([][2]int{{10, 20}, {30, 40}, {50, 60}, {70, 72}}, [][2]int{{10, 12}, {35, 36}, {58, 60}, {70, 72}})
	want := [][2]int{{13, 20}, {30, 34}, {37, 40}, {50, 57}}
	if !slices.Equal(got, want) {
		t.Errorf("blocksWithout() = %v, want %v", got, want)
	}
}

func TestThreePhaseSnapshotReadsExpectedChunks(t *testing.T) {
	reader := &fakeReader{}
	registers, err := NewSnapshotClientWithReader(reader, 1, ThreePhaseHV).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reader.calls != 5 || !has(registers, 0x0092) {
		t.Errorf("Read calls = %d with 0x0092 read = %v, want 5 with it", reader.calls, has(registers, 0x0092))
	}
}

// The power step decides a scale, so it must not go with a newer setting that a unit lacks.
func TestPowerStepSurvivesTheLossOfOtherSettings(t *testing.T) {
	for _, test := range []struct {
		name    string
		missing [][2]int
		polls   int // that may fail first
	}{
		{"grid type", [][2]int{{0x0118, 0x011E}}, 3},
		{"external meter", [][2]int{{0x0144, 0x0146}}, 3},
		{"both", [][2]int{{0x0118, 0x011E}, {0x0144, 0x0146}}, 6},
	} {
		poll, log := optionalFixture(&partialReader{missing: test.missing})
		for range test.polls {
			_, _ = poll()
		}
		for number := range 200 { // over the attempts to read them again
			registers, err := poll()
			if err != nil {
				t.Fatalf("%s: poll %d after giving up: %v", test.name, number+1, err)
			}
			if !has(registers, 0x0036) {
				t.Fatalf("%s: poll %d lost the power step", test.name, number+1)
			}
			for _, missing := range test.missing {
				if has(registers, missing[0]) {
					t.Fatalf("%s: 0x%04X was read", test.name, missing[0])
				}
			}
		}
		if warnings := strings.Count(log.String(), "level=WARN"); warnings != len(test.missing) {
			t.Errorf("%s: %d warnings, want one per range:\n%s", test.name, warnings, log)
		}
	}
}

// A busy logger loses requests at random. That says nothing about the settings registers.
func TestFailuresElsewhereDoNotCostTheSettings(t *testing.T) {
	for _, test := range []struct {
		start int
		lost  string // in every poll; the first two are its two attempts
	}{{0x0096, "xx"}, {0x0036, "xx"}, {0x00FA, "xx"}, {0x0096, "xx.x"}} {
		start := test.start
		reader := &partialReader{lost: make(map[int]string)}
		poll, log := optionalFixture(reader)
		for number := range 10 {
			reader.lost[start] = test.lost
			if _, err := poll(); err == nil {
				t.Fatalf("block 0x%04X: poll %d succeeded", start, number+1)
			}
			reader.lost[start] = ""
		}
		registers, err := poll()
		if err != nil || !has(registers, 0x0036) || !has(registers, 0x011E) || !has(registers, 0x0146) {
			t.Errorf("block 0x%04X: error %v, settings read = %v %v %v, want all", start, err, has(registers, 0x0036), has(registers, 0x011E), has(registers, 0x0146))
		}
		if strings.Contains(log.String(), "WARN") {
			t.Errorf("block 0x%04X: lost requests were reported as missing registers:\n%s", start, log)
		}
	}
}

// The client blames a range when its request fails with it and works without it. That needs the
// range in one request, and no second range in the same one.
func TestEachOptionalRangeHasItsOwnRequest(t *testing.T) {
	for _, profile := range profiles {
		reader := &partialReader{}
		if _, err := NewSnapshotClientWithReader(reader, 1, profile).Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		owners := make(map[int][2]int)
		for _, registers := range profile.OptionalRegisters {
			optional, found := optionalRange{registers: registers}, false
			for _, request := range reader.requests {
				if !optional.isIn([2]int{request[0], request[0] + request[1] - 1}) {
					continue
				}
				found = true
				if other, taken := owners[request[0]]; taken {
					t.Errorf("%s: %s shares a request with 0x%04X-0x%04X", profile.Name, &optional, other[0], other[1])
				}
				owners[request[0]] = registers
			}
			if !found {
				t.Errorf("%s: %s is not inside one request", profile.Name, &optional)
			}
		}
	}
}
