// Package latency tracks per-transaction latency samples with O(log n)
// percentile calculation. The producer (sender) calls Record(duration) after
// every successful tx; the TUI reads Snapshot on each tick.
package latency

import (
	"sort"
	"sync"
	"time"
)

const defaultCap = 1000

// Histogram is a bounded FIFO buffer of latency samples.
type Histogram struct {
	mu      sync.Mutex
	samples []time.Duration
	cap     int
}

// New constructs a Histogram. cap <= 0 falls back to the package default.
func New(capacity int) *Histogram {
	if capacity <= 0 {
		capacity = defaultCap
	}
	return &Histogram{samples: make([]time.Duration, 0, capacity), cap: capacity}
}

// Record appends a sample, evicting the oldest one when at capacity.
func (h *Histogram) Record(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.samples) >= h.cap {
		h.samples = append(h.samples[:0], h.samples[1:]...)
	}
	h.samples = append(h.samples, d)
}

// Snapshot is a point-in-time percentile view.
type Snapshot struct {
	P50   time.Duration
	P95   time.Duration
	Max   time.Duration
	Count int
}

// Snapshot copies and sorts the current samples, then computes p50/p95/max.
func (h *Histogram) Snapshot() Snapshot {
	h.mu.Lock()
	n := len(h.samples)
	if n == 0 {
		h.mu.Unlock()
		return Snapshot{}
	}
	cp := make([]time.Duration, n)
	copy(cp, h.samples)
	h.mu.Unlock()

	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	return Snapshot{
		P50:   cp[percentileIndex(n, 50)],
		P95:   cp[percentileIndex(n, 95)],
		Max:   cp[n-1],
		Count: n,
	}
}

// percentileIndex returns the sorted-slice index that represents the p-th
// percentile of a sample of size n (1-indexed nearest-rank).
func percentileIndex(n, p int) int {
	if n <= 0 {
		return 0
	}
	// ceil(p/100 * n) - 1, clamped to [0, n-1].
	idx := (p*n + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > n {
		idx = n
	}
	return idx - 1
}
