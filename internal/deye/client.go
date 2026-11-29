package deye

import (
	"context"
	"fmt"
	"maps"
	"math"
	"time"

	"github.com/snowirbis/solarman"
)

const maxRegistersPerRequest = 100

type RegisterReader interface {
	Read(startRegister, registerCount int) (map[int]uint16, error)
	Close() error
}

type SnapshotClient struct {
	reader    RegisterReader
	blocks    [][2]int
	attempts  int
	retryWait time.Duration
}

// NewReader dials the logger. It is separate from SnapshotClient because the identity
// block must be read before the profile — and therefore the register blocks — is known.
func NewReader(address string, loggerSerial uint32, timeout time.Duration) RegisterReader {
	timeoutSeconds := max(1, int(math.Ceil(timeout.Seconds())))
	logger := solarman.Init(address, loggerSerial, timeoutSeconds)
	logger.SetMeta(0xA5, 0x15, 0x4510, 0x1510)
	return logger
}

func NewSnapshotClient(address string, loggerSerial uint32, timeout time.Duration, attempts int, profile Profile) *SnapshotClient {
	return &SnapshotClient{
		reader:    NewReader(address, loggerSerial, timeout),
		blocks:    profile.RegisterBlocks,
		attempts:  attempts,
		retryWait: 150 * time.Millisecond,
	}
}

func NewSnapshotClientWithReader(reader RegisterReader, attempts int, profile Profile) *SnapshotClient {
	return &SnapshotClient{reader: reader, blocks: profile.RegisterBlocks, attempts: attempts, retryWait: time.Millisecond}
}

// ReadIdentityRegisters reads the block describing the inverter itself. Register 0x0000
// selects the profile; the remainder supplies model detail whose meaning depends on the
// profile chosen, so interpretation is left to Profile.Identity.
func ReadIdentityRegisters(reader RegisterReader) (map[int]uint16, error) {
	count := identityBlockEnd - identityBlockStart + 1
	values, err := reader.Read(identityBlockStart, count)
	if err != nil {
		return nil, fmt.Errorf("read identity registers 0x%04X+%d: %w", identityBlockStart, count, err)
	}
	if _, ok := values[deviceTypeRegister]; !ok {
		return nil, fmt.Errorf("read identity registers 0x%04X+%d: device type register 0x%04X missing",
			identityBlockStart, count, deviceTypeRegister)
	}
	return values, nil
}

func (c *SnapshotClient) Snapshot(ctx context.Context) (map[int]uint16, error) {
	var lastErr error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		registers, err := c.readAll()
		if err == nil {
			return registers, nil
		}
		lastErr = err
		_ = c.reader.Close()
		if attempt == c.attempts {
			break
		}
		timer := time.NewTimer(c.retryWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, fmt.Errorf("read complete inverter snapshot after %d attempt(s): %w", c.attempts, lastErr)
}

func (c *SnapshotClient) readAll() (map[int]uint16, error) {
	registers := make(map[int]uint16)
	for _, block := range c.blocks {
		for start := block[0]; start <= block[1]; start += maxRegistersPerRequest {
			count := min(maxRegistersPerRequest, block[1]-start+1)
			values, err := c.reader.Read(start, count)
			if err != nil {
				return nil, fmt.Errorf("read registers 0x%04X+%d: %w", start, count, err)
			}
			if len(values) != count {
				return nil, fmt.Errorf("read registers 0x%04X+%d: received %d values", start, count, len(values))
			}
			maps.Copy(registers, values)
		}
	}
	return registers, nil
}

func (c *SnapshotClient) Close() error {
	return c.reader.Close()
}
