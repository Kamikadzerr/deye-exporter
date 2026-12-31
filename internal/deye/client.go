package deye

import (
	"context"
	"errors"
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
	// optionalStrikes is how many failed polls must be the fault of an optional range before the
	// inverter counts as not having it.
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

	optional []*optionalRange
}

// optionalRange tracks one range of the profile's OptionalRegisters. Each has its own state,
// because they came with different firmware versions: the power step selects a scale and must not
// go because a unit lacks a newer setting.
type optionalRange struct {
	registers [2]int
	// answered is set once the inverter has answered the range, and never cleared: from then on
	// a failure is an outage.
	answered bool
	strikes  int
	dropped  bool
	retryAt  time.Time
}

func (r *optionalRange) isIn(request [2]int) bool {
	return r.registers[0] >= request[0] && r.registers[1] <= request[1]
}

func (r *optionalRange) String() string {
	return fmt.Sprintf("0x%04X-0x%04X", r.registers[0], r.registers[1])
}

// requestError names the request that failed.
type requestError struct {
	start, count int
	err          error
}

func (e *requestError) Error() string {
	return fmt.Sprintf("read registers 0x%04X+%d: %v", e.start, e.count, e.err)
}

func (e *requestError) Unwrap() error { return e.err }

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
	client := &SnapshotClient{
		reader:    reader,
		blocks:    profile.RegisterBlocks,
		attempts:  attempts,
		retryWait: time.Millisecond,
		logger:    slog.New(slog.DiscardHandler),
		now:       time.Now,
	}
	for _, registers := range profile.OptionalRegisters {
		client.optional = append(client.optional, &optionalRange{registers: registers})
	}
	return client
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

// Snapshot reads every block of the profile. An inverter that has never answered one of the
// optional ranges is polled without that range after a few failures, so that a setting it does
// not have cannot cost it the measurements it does have.
func (c *SnapshotClient) Snapshot(ctx context.Context) (map[int]uint16, error) {
	if registers, ok := c.retryDropped(); ok {
		return registers, nil
	}
	registers, err := c.readWithRetries(ctx, c.presentBlocks())
	if err != nil {
		if ctx.Err() == nil {
			c.countStrike(err)
		}
		return nil, err
	}
	return registers, nil
}

// presentBlocks is the profile's blocks without the ranges the inverter does not have.
func (c *SnapshotClient) presentBlocks() [][2]int {
	var dropped [][2]int
	for _, optional := range c.optional {
		if optional.dropped {
			dropped = append(dropped, optional.registers)
		}
	}
	return blocksWithout(c.blocks, dropped)
}

// retryDropped takes a snapshot with one dropped range in it when that is due. It reads the whole
// snapshot, because the range counts as present only when the polls work with it.
func (c *SnapshotClient) retryDropped() (map[int]uint16, bool) {
	for _, optional := range c.optional {
		if !optional.dropped || c.now().Before(optional.retryAt) {
			continue
		}
		optional.dropped = false
		registers, err := c.readAll(c.presentBlocks())
		if err != nil {
			_ = c.reader.Close()
			optional.dropped = true
			optional.retryAt = c.now().Add(optionalRetryInterval)
			return nil, false
		}
		c.logger.Info("inverter answers settings registers again", "registers", optional.String())
		return registers, true
	}
	return nil, false
}

// countStrike decides after a failed poll whether an optional range is to blame: the request that
// failed must work without the range and then fail again with it. Anything else is a lost request
// or an outage and says nothing about the registers.
func (c *SnapshotClient) countStrike(cause error) {
	var failed *requestError
	if !errors.As(cause, &failed) {
		return
	}
	request := [2]int{failed.start, failed.start + failed.count - 1}
	for _, optional := range c.optional {
		if optional.answered || optional.dropped || !optional.isIn(request) {
			continue
		}
		if _, err := c.readAll(blocksWithout([][2]int{request}, [][2]int{optional.registers})); err != nil {
			_ = c.reader.Close()
			optional.strikes = 0
			return
		}
		if _, err := c.readAll([][2]int{request}); err == nil {
			return
		}
		_ = c.reader.Close()
		optional.strikes++
		if optional.strikes < optionalStrikes {
			return
		}
		optional.dropped = true
		optional.retryAt = c.now().Add(optionalRetryInterval)
		c.logger.Warn("inverter does not answer some settings registers; continuing without them",
			"registers", optional.String(), "error", cause)
	}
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
				return nil, &requestError{start, count, err}
			}
			if len(values) != count {
				return nil, &requestError{start, count, fmt.Errorf("received %d values", len(values))}
			}
			maps.Copy(registers, values)
			for _, optional := range c.optional {
				if optional.isIn([2]int{start, start + count - 1}) {
					optional.answered = true
				}
			}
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
