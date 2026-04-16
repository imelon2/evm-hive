package rate

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDurationStopsAfterElapsed(t *testing.T) {
	cfg := Config{Kind: "duration", DurationMs: 50}
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Calls before duration expires should succeed.
	for i := 0; i < 5; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("expected nil before expiry, got %v", err)
		}
	}

	time.Sleep(80 * time.Millisecond)

	if err := g.Acquire(ctx); err != ErrStopped {
		t.Fatalf("expected ErrStopped after expiry, got %v", err)
	}
	if !g.ShouldStop() {
		t.Fatal("expected ShouldStop() == true after expiry")
	}
}

func TestCountExactlyN(t *testing.T) {
	const N = 100
	cfg := Config{Kind: "count", Count: N}
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var success atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				err := g.Acquire(ctx)
				if err == ErrStopped {
					return
				}
				if err != nil {
					t.Errorf("unexpected error: %v", err)
					return
				}
				success.Add(1)
				return
			}
		}()
	}
	wg.Wait()

	if got := success.Load(); got != N {
		t.Fatalf("expected exactly %d successful acquires, got %d", N, got)
	}
}

func TestRpsApproxRate(t *testing.T) {
	cfg := Config{Kind: "targetRps", TargetRps: 200}
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var count int64
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := g.Acquire(ctx); err != nil {
			t.Fatal(err)
		}
		count++
	}

	// Expect roughly 100 (200 rps * 0.5s = 100), ±20% tolerance → [80, 120].
	if count < 80 || count > 120 {
		t.Fatalf("expected count in [80, 120], got %d", count)
	}
}

func TestHybridStopsOnDuration(t *testing.T) {
	cfg := Config{Kind: "hybrid", TargetRps: 1000, DurationMs: 50}
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	start := time.Now()
	for {
		err := g.Acquire(ctx)
		if err == ErrStopped {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	if elapsed > 80*time.Millisecond {
		t.Fatalf("hybrid did not stop within 80ms, elapsed=%v", elapsed)
	}
}

func TestContextCancelReturnsQuickly(t *testing.T) {
	kinds := []Config{
		{Kind: "duration", DurationMs: 10000},
		{Kind: "count", Count: 1000000},
		{Kind: "targetRps", TargetRps: 1},
		{Kind: "hybrid", TargetRps: 1, DurationMs: 10000},
		{Kind: "interval", IntervalMs: 10000},
	}

	for _, cfg := range kinds {
		cfg := cfg
		t.Run(cfg.Kind, func(t *testing.T) {
			g, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			const goroutines = 8
			done := make(chan error, goroutines)

			var wg sync.WaitGroup
			for i := 0; i < goroutines; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					// For count governor, burn through some permits first so goroutines block.
					// For others they will block in Wait or timer check.
					err := g.Acquire(ctx)
					done <- err
				}()
			}

			// Give goroutines a moment to enter Acquire, then cancel.
			time.Sleep(10 * time.Millisecond)
			cancel()

			wg.Wait()
			close(done)

			deadline := time.After(100 * time.Millisecond)
			for err := range done {
				select {
				case <-deadline:
					t.Fatal("goroutines did not return within 100ms after cancel")
				default:
				}
				if err != nil && err != context.Canceled && err != ErrStopped {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestIntervalSpacing(t *testing.T) {
	const intervalMs = 50
	g, err := New(Config{Kind: "interval", IntervalMs: intervalMs})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 1st Acquire: immediate.
	t0 := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatalf("1st Acquire: %v", err)
	}
	if d := time.Since(t0); d > 20*time.Millisecond {
		t.Fatalf("1st Acquire should be immediate, took %v", d)
	}
	g.Done(ctx)

	// 2nd Acquire: at least intervalMs after Done.
	t1 := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatalf("2nd Acquire: %v", err)
	}
	if d := time.Since(t1); d < 45*time.Millisecond {
		t.Fatalf("2nd Acquire should have waited ~%dms, waited %v", intervalMs, d)
	}
	g.Done(ctx)

	// 3rd Acquire: again at least intervalMs.
	t2 := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatalf("3rd Acquire: %v", err)
	}
	if d := time.Since(t2); d < 45*time.Millisecond {
		t.Fatalf("3rd Acquire should have waited ~%dms, waited %v", intervalMs, d)
	}
}

func TestIntervalCancelDuringWait(t *testing.T) {
	g, err := New(Config{Kind: "interval", IntervalMs: 5000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Prime lastDone so the next Acquire blocks on the 5s timer.
	if err := g.Acquire(ctx); err != nil {
		t.Fatalf("priming Acquire: %v", err)
	}
	g.Done(ctx)

	done := make(chan error, 1)
	go func() { done <- g.Acquire(ctx) }()

	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Acquire did not return within 200ms after cancel")
	}
}

func TestIntervalNeverStops(t *testing.T) {
	g, err := New(Config{Kind: "interval", IntervalMs: 1})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("cycle %d Acquire: %v", i, err)
		}
		g.Done(ctx)
		if g.ShouldStop() {
			t.Fatalf("ShouldStop true after cycle %d; interval mode must never stop", i)
		}
	}
}

func TestNewValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"empty kind", Config{Kind: ""}},
		{"unknown kind", Config{Kind: "foo"}},
		{"count zero", Config{Kind: "count", Count: 0}},
		{"targetRps zero", Config{Kind: "targetRps", TargetRps: 0}},
		{"hybrid missing DurationMs", Config{Kind: "hybrid", TargetRps: 10, DurationMs: 0}},
		{"hybrid missing TargetRps", Config{Kind: "hybrid", TargetRps: 0, DurationMs: 100}},
		{"duration zero", Config{Kind: "duration", DurationMs: 0}},
		{"interval zero", Config{Kind: "interval", IntervalMs: 0}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(tc.cfg)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}
