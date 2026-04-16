package rate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	xrate "golang.org/x/time/rate"
)

// ErrStopped is returned by Acquire when the governor has decided the run should end.
var ErrStopped = errors.New("rate: governor stopped")

// Governor controls the rate at which transactions are sent.
type Governor interface {
	// Acquire blocks until the next send is allowed.
	// Returns ctx.Err() on context cancel.
	// Returns ErrStopped when the governor has decided the run should end.
	Acquire(ctx context.Context) error

	// Done is called by the sender once a tx attempt completes (success or failure).
	Done(ctx context.Context)

	// ShouldStop returns true when no more Acquire calls should happen.
	ShouldStop() bool
}

// Config mirrors the config.RateModeConfig shape (decoupled to avoid import cycle).
type Config struct {
	Kind       string // duration | count | targetRps | hybrid | interval
	DurationMs int
	Count      int
	TargetRps  int
	IntervalMs int // required for kind="interval": gap between Done and next Acquire
}

// New constructs a Governor from cfg.
func New(cfg Config) (Governor, error) {
	switch cfg.Kind {
	case "duration":
		if cfg.DurationMs <= 0 {
			return nil, fmt.Errorf("rate: duration kind requires DurationMs > 0")
		}
		return &durationGovernor{duration: time.Duration(cfg.DurationMs) * time.Millisecond}, nil
	case "count":
		if cfg.Count <= 0 {
			return nil, fmt.Errorf("rate: count kind requires Count > 0")
		}
		g := &countGovernor{}
		g.remaining.Store(int64(cfg.Count))
		return g, nil
	case "targetRps":
		if cfg.TargetRps <= 0 {
			return nil, fmt.Errorf("rate: targetRps kind requires TargetRps > 0")
		}
		return newRpsGovernor(cfg.TargetRps), nil
	case "hybrid":
		if cfg.TargetRps <= 0 {
			return nil, fmt.Errorf("rate: hybrid kind requires TargetRps > 0")
		}
		if cfg.DurationMs <= 0 {
			return nil, fmt.Errorf("rate: hybrid kind requires DurationMs > 0")
		}
		return &hybridGovernor{
			rps:      newRpsGovernor(cfg.TargetRps),
			duration: &durationGovernor{duration: time.Duration(cfg.DurationMs) * time.Millisecond},
		}, nil
	case "interval":
		if cfg.IntervalMs <= 0 {
			return nil, fmt.Errorf("rate: interval kind requires IntervalMs > 0")
		}
		return &intervalGovernor{interval: time.Duration(cfg.IntervalMs) * time.Millisecond}, nil
	case "":
		return nil, fmt.Errorf("rate: Kind must not be empty")
	default:
		return nil, fmt.Errorf("rate: unknown Kind %q", cfg.Kind)
	}
}

// ---------------------------------------------------------------------------
// durationGovernor
// ---------------------------------------------------------------------------

type durationGovernor struct {
	duration time.Duration
	// started is set to 1 on the first Acquire call.
	started atomic.Int32
	// stopped is set to 1 when the timer fires.
	stopped atomic.Int32
	// timer is created once on the first Acquire.
	timer *time.Timer
}

func (g *durationGovernor) Acquire(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Lazy-start the timer on the first call.
	if g.started.CompareAndSwap(0, 1) {
		g.timer = time.AfterFunc(g.duration, func() {
			g.stopped.Store(1)
		})
	}
	if g.stopped.Load() == 1 {
		return ErrStopped
	}
	return nil
}

func (g *durationGovernor) Done(_ context.Context) {}

func (g *durationGovernor) ShouldStop() bool {
	return g.stopped.Load() == 1
}

// ---------------------------------------------------------------------------
// countGovernor
// ---------------------------------------------------------------------------

type countGovernor struct {
	remaining atomic.Int64
}

func (g *countGovernor) Acquire(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for {
		cur := g.remaining.Load()
		if cur <= 0 {
			return ErrStopped
		}
		if g.remaining.CompareAndSwap(cur, cur-1) {
			return nil
		}
	}
}

func (g *countGovernor) Done(_ context.Context) {}

func (g *countGovernor) ShouldStop() bool {
	return g.remaining.Load() <= 0
}

// ---------------------------------------------------------------------------
// rpsGovernor
// ---------------------------------------------------------------------------

type rpsGovernor struct {
	limiter *xrate.Limiter
}

func newRpsGovernor(rps int) *rpsGovernor {
	burst := rps / 10
	if burst < 1 {
		burst = 1
	}
	// burst = rps/10 (min 1) — lets transient stalls catch up without unbounded thundering herd
	return &rpsGovernor{
		limiter: xrate.NewLimiter(xrate.Limit(rps), burst),
	}
}

func (g *rpsGovernor) Acquire(ctx context.Context) error {
	return g.limiter.Wait(ctx)
}

func (g *rpsGovernor) Done(_ context.Context) {}

func (g *rpsGovernor) ShouldStop() bool { return false }

// ---------------------------------------------------------------------------
// hybridGovernor
// ---------------------------------------------------------------------------

type hybridGovernor struct {
	rps      *rpsGovernor
	duration *durationGovernor
}

func (g *hybridGovernor) Acquire(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if g.duration.ShouldStop() {
		return ErrStopped
	}
	// Ensure the duration timer is started.
	if g.duration.started.CompareAndSwap(0, 1) {
		g.duration.timer = time.AfterFunc(g.duration.duration, func() {
			g.duration.stopped.Store(1)
		})
	}
	// Wait for RPS slot (honors ctx cancellation).
	if err := g.rps.limiter.Wait(ctx); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	// After waiting, check if duration expired while we were waiting.
	if g.duration.ShouldStop() {
		return ErrStopped
	}
	return nil
}

func (g *hybridGovernor) Done(_ context.Context) {}

func (g *hybridGovernor) ShouldStop() bool {
	return g.duration.ShouldStop()
}

// ---------------------------------------------------------------------------
// intervalGovernor — fires one tx every `interval` after the previous Done.
// Never stops on its own: only ctx cancel terminates Acquire.
// ---------------------------------------------------------------------------

type intervalGovernor struct {
	interval time.Duration
	mu       sync.Mutex
	lastDone time.Time // zero value until first Done()
}

func (g *intervalGovernor) Acquire(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	g.mu.Lock()
	last := g.lastDone
	g.mu.Unlock()
	if last.IsZero() {
		return nil
	}
	wait := g.interval - time.Since(last)
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (g *intervalGovernor) Done(_ context.Context) {
	g.mu.Lock()
	g.lastDone = time.Now()
	g.mu.Unlock()
}

func (g *intervalGovernor) ShouldStop() bool { return false }
