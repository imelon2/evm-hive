package tui

import (
	"context"
	"testing"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
	"github.com/gdamore/tcell/v2"
)

func newSimScreen() tcell.Screen {
	s := tcell.NewSimulationScreen("UTF-8")
	_ = s.Init()
	s.SetSize(120, 40)
	return s
}

// TestNewForTTY_LifecycleRaces starts NewForTTY with a simulation screen,
// waits 100ms, calls Stop, then Wait. Must not deadlock within 2s.
func TestNewForTTY_LifecycleRaces(t *testing.T) {
	metrics := metrics.New()
	out := NewForTTY(Header{
		ChainID:  "1",
		Endpoint: "http://localhost:8545",
		TxType:   "eip1559",
		TxKind:   "eth_transfer",
		RateKind: "duration",
		WalletN:  10,
	}, metrics, 50)

	ttyOut := out.(*ttyOutput)
	ttyOut.setScreenForTest(newSimScreen())

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	out.Stop()

	done := make(chan struct{})
	go func() {
		out.Wait()
		close(done)
	}()

	select {
	case <-done:
		// ok
	case <-time.After(2 * time.Second):
		t.Fatal("Wait() did not return within 2s — possible goroutine leak")
	}
}

// TestTTYSnapshotRender verifies that after at least one refresh tick,
// QueueUpdateDraw has been called at least once.
func TestTTYSnapshotRender(t *testing.T) {
	metrics := metrics.New()
	metrics.RecordSent()
	metrics.RecordOk()
	metrics.RecordReadOk("eth_blockNumber")

	out := NewForTTY(Header{
		ChainID:  "137",
		Endpoint: "http://polygon:8545",
		TxType:   "legacy",
		TxKind:   "erc20_transfer",
		RateKind: "targetRps",
		WalletN:  5,
	}, metrics, 50)

	ttyOut := out.(*ttyOutput)
	ttyOut.setScreenForTest(newSimScreen())

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Wait long enough for at least one tick (refreshMs=50, wait 200ms)
	time.Sleep(200 * time.Millisecond)
	out.Stop()
	out.Wait()

	if count := ttyOut.DrawCount(); count < 1 {
		t.Errorf("expected at least 1 QueueUpdateDraw call, got %d", count)
	}
}

// TestTTYStopIsIdempotent verifies Stop can be called multiple times without panic.
func TestTTYStopIsIdempotent(t *testing.T) {
	metrics := metrics.New()
	out := NewForTTY(Header{}, metrics, 50)
	ttyOut := out.(*ttyOutput)
	ttyOut.setScreenForTest(newSimScreen())

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	out.Stop()
	out.Stop() // must not panic
	out.Wait()
}

// TestTTYContextCancelStops verifies that canceling the context stops the output.
func TestTTYContextCancelStops(t *testing.T) {
	metrics := metrics.New()
	out := NewForTTY(Header{}, metrics, 50)
	ttyOut := out.(*ttyOutput)
	ttyOut.setScreenForTest(newSimScreen())

	ctx, cancel := context.WithCancel(context.Background())
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	cancel()

	done := make(chan struct{})
	go func() {
		out.Wait()
		close(done)
	}()

	select {
	case <-done:
		// ok
	case <-time.After(2 * time.Second):
		t.Fatal("Wait() did not return within 2s after context cancel")
	}
}
