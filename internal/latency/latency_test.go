package latency

import (
	"sync"
	"testing"
	"time"
)

func TestEmpty(t *testing.T) {
	h := New(10)
	snap := h.Snapshot()
	if snap.Count != 0 || snap.P50 != 0 || snap.P95 != 0 || snap.Max != 0 {
		t.Errorf("empty Snapshot = %+v, want zero", snap)
	}
}

func TestPercentiles(t *testing.T) {
	h := New(100)
	for i := 1; i <= 100; i++ {
		h.Record(time.Duration(i) * time.Millisecond)
	}
	snap := h.Snapshot()
	if snap.Count != 100 {
		t.Fatalf("Count = %d, want 100", snap.Count)
	}
	// 1..100 ms: p50 = 50ms, p95 = 95ms, max = 100ms.
	if snap.P50 != 50*time.Millisecond {
		t.Errorf("P50 = %v, want 50ms", snap.P50)
	}
	if snap.P95 != 95*time.Millisecond {
		t.Errorf("P95 = %v, want 95ms", snap.P95)
	}
	if snap.Max != 100*time.Millisecond {
		t.Errorf("Max = %v, want 100ms", snap.Max)
	}
}

func TestCapFIFO(t *testing.T) {
	h := New(5)
	for i := 1; i <= 10; i++ {
		h.Record(time.Duration(i) * time.Millisecond)
	}
	snap := h.Snapshot()
	if snap.Count != 5 {
		t.Fatalf("Count = %d, want 5", snap.Count)
	}
	// After 10 records on cap=5, only 6..10 ms remain.
	if snap.Max != 10*time.Millisecond {
		t.Errorf("Max = %v, want 10ms", snap.Max)
	}
	if snap.P50 < 7*time.Millisecond || snap.P50 > 9*time.Millisecond {
		t.Errorf("P50 = %v, want in [7ms, 9ms]", snap.P50)
	}
}

func TestConcurrentRecord(t *testing.T) {
	h := New(200)
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				h.Record(time.Millisecond)
			}
		}()
	}
	wg.Wait()
	snap := h.Snapshot()
	if snap.Count != 200 {
		t.Errorf("Count = %d, want 200", snap.Count)
	}
}
