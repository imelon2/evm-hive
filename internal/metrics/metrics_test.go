package metrics

import (
	"math"
	"testing"
	"time"
)

func TestSnapshotRpsAvg(t *testing.T) {
	m := New()
	for i := 0; i < 5; i++ {
		m.RecordSent()
		time.Sleep(10 * time.Millisecond)
	}
	snap := m.Snapshot()
	if snap.SentTotal != 5 {
		t.Fatalf("SentTotal = %d, want 5", snap.SentTotal)
	}
	if snap.RpsAvg <= 0 {
		t.Fatalf("RpsAvg = %v, want > 0", snap.RpsAvg)
	}
}

func TestSnapshotRpsPeak(t *testing.T) {
	m := New()

	// Burst: 50 sends within 10 ms to lift RpsNow.
	for i := 0; i < 50; i++ {
		m.RecordSent()
	}
	first := m.Snapshot()
	if first.RpsPeak <= 0 {
		t.Fatalf("RpsPeak after burst = %v, want > 0", first.RpsPeak)
	}

	// Wait for the sliding window to decay so RpsNow drops below peak.
	time.Sleep(1200 * time.Millisecond)
	second := m.Snapshot()
	if second.RpsNow >= first.RpsPeak {
		t.Skipf("RpsNow (%.2f) did not decay below first peak (%.2f); timing-dependent", second.RpsNow, first.RpsPeak)
	}
	if second.RpsPeak < first.RpsPeak {
		t.Fatalf("RpsPeak decreased: first=%.2f second=%.2f", first.RpsPeak, second.RpsPeak)
	}
}

func TestSnapshotSuccessRate(t *testing.T) {
	m := New()

	// No completed tx yet — NaN.
	snap := m.Snapshot()
	if !math.IsNaN(snap.SuccessRate()) {
		t.Fatalf("SuccessRate with no done = %v, want NaN", snap.SuccessRate())
	}

	// 9 ok, 1 fail → 90.0.
	for i := 0; i < 9; i++ {
		m.RecordOk()
	}
	m.RecordFail()
	snap = m.Snapshot()
	got := snap.SuccessRate()
	if got < 89.99 || got > 90.01 {
		t.Fatalf("SuccessRate = %v, want 90.0", got)
	}
}
