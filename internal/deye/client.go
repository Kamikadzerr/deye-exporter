package deye

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/snowirbis/solarman"
)

const (
	maxRegistersPerRequest = 100
	// optionalStrikes is how many polls in a row must fail with the optional registers and work
	// without them before the inverter counts as not having them.
	optionalStrikes = 3
	// optionalRetryInterval spaces the attempts to read them again after that.
	optionalRetryInterval = 5 * time.Minute
)

type RegisterReader interface {
	Read(startRegister, registerCount int) (map[int]uint16, error)
	Close() error
}

type SnapshotClient struct {
	reader    RegisterReader
	blocks    [][2]int
	attempts  int
	retryWait time.Duration
	logger    *slog.Logger
	now       func() time.Time

	// requiredBlocks is blocks without the profile's optional registers.
	requiredBlocks [][2]int
	// answered is set once the inverter has answered every block, and never cleared: from then
	// on a failure is an outage. The optional registers can select a scale, so they must not
	// disappear from a snapshot because of one.
	answered        bool
	strikes         int
	requiredOnly    bool
	retryOptionalAt time.Time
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
	client := NewSnapshotClientWithReader(NewReader(address, loggerSerial, timeout), attempts, profile)
	client.retryWait = 150 * time.Millisecond
	return client
}

func NewSnapshotClientWithReader(reader RegisterReader, attempts int, profile Profile) *SnapshotClient {
	return &SnapshotClient{
		reader:         reader,
		blocks:         profile.RegisterBlocks,
		requiredBlocks: blocksWithout(profile.RegisterBlocks, profile.OptionalRegisters),
		attempts:       attempts,
		retryWait:      time.Millisecond,
		logger:         slog.New(slog.DiscardHandler),
		now:            time.Now,
	}
}

// WithLogger sets where the client reports registers it had to give up.
func (c *SnapshotClient) WithLogger(logger *slog.Logger) *SnapshotClient {
	c.logger = logger
	return c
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

// Snapshot reads every block of the profile. An inverter that has never answered the optional
// registers is polled without them after a few failures, so that settings it does not have
// cannot cost it the measurements it does have.
func (c *SnapshotClient) Snapshot(ctx context.Context) (map[int]uint16, error) {
	if c.requiredOnly {
		if c.now().Before(c.retryOptionalAt) {
			return c.readWithRetries(ctx, c.requiredBlocks)
		}
		registers, err := c.readAll(c.blocks)
		if err != nil {
			_ = c.reader.Close()
			c.retryOptionalAt = c.now().Add(optionalRetryInterval)
			return c.readWithRetries(ctx, c.requiredBlocks)
		}
		c.requiredOnly, c.answered = false, true
		c.logger.Info("inverter answers its settings registers again")
		return registers, nil
	}

	registers, err := c.readWithRetries(ctx, c.blocks)
	if err == nil {
		c.answered = true
		return registers, nil
	}
	if !c.answered && ctx.Err() == nil {
		c.countStrike(err)
	}
	return nil, err
}

// countStrike decides after a failed poll whether the optional registers are to blame.
func (c *SnapshotClient) countStrike(cause error) {
	if _, err := c.readAll(c.requiredBlocks); err != nil {
		_ = c.reader.Close()
		c.strikes = 0
		return
	}
	c.strikes++
	if c.strikes < optionalStrikes {
		return
	}
	c.requiredOnly = true
	c.retryOptionalAt = c.now().Add(optionalRetryInterval)
	c.logger.Warn("inverter does not answer some settings registers; continuing without them", "error", cause)
}

func (c *SnapshotClient) readWithRetries(ctx context.Context, blocks [][2]int) (map[int]uint16, error) {
	var lastErr error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		registers, err := c.readAll(blocks)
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

func (c *SnapshotClient) readAll(blocks [][2]int) (map[int]uint16, error) {
	registers := make(map[int]uint16)
	for _, block := range blocks {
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

// blocksWithout cuts inclusive ranges out of inclusive blocks.
func blocksWithout(blocks, removed [][2]int) [][2]int {
	remaining := slices.Clone(blocks)
	for _, cut := range removed {
		var next [][2]int
		for _, block := range remaining {
			if cut[1] < block[0] || cut[0] > block[1] {
				next = append(next, block)
				continue
			}
			if block[0] < cut[0] {
				next = append(next, [2]int{block[0], cut[0] - 1})
			}
			if block[1] > cut[1] {
				next = append(next, [2]int{cut[1] + 1, block[1]})
			}
		}
		remaining = next
	}
	return remaining
}

func (c *SnapshotClient) Close() error {
	return c.reader.Close()
}
