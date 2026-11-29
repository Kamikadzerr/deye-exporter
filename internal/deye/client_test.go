package deye

import (
	"context"
	"errors"
	"strings"
	"testing"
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
	for _, address := range []int{0x003F, 0x0070, 0x0096, 0x00F9, 0x00FA, 0x0117, 0x0138, 0x0143} {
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
