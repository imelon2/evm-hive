// Package metrics provides shared counters and snapshots used by sender,
// readrpc, tui, and runner without creating import cycles.
package metrics

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const (
	rpsNumBuckets = 10
	rpsBucketMs   = 100 // each bucket covers 100 ms
	rpsWindowMs   = rpsNumBuckets * rpsBucketMs
)

// rpsBucket is one 100 ms slot in the sliding RPS window.
type rpsBucket struct {
	timestampMs int64 // which 100 ms epoch this bucket belongs to
	count       atomic.Uint64
}

// Metrics tracks send/ok/fail counters and a sliding-window RPS estimate.
// All methods are safe for concurrent use.
type Metrics struct {
	sentTotal atomic.Uint64
	okTotal   atomic.Uint64
	failTotal atomic.Uint64

	startedAt time.Time

	// sliding RPS window; mu also guards peakRps.
	mu      sync.Mutex
	buckets [rpsNumBuckets]rpsBucket
	peakRps float64

	// read-RPC counters
	readMu   sync.RWMutex
	readOk   map[string]*atomic.Uint64
	readFail map[string]*atomic.Uint64
}

// New constructs a zero-value Metrics ready for use. The "since start" clock
// used for RpsAvg begins here.
func New() *Metrics {
	return &Metrics{
		startedAt: time.Now(),
		readOk:    make(map[string]*atomic.Uint64),
		readFail:  make(map[string]*atomic.Uint64),
	}
}

// RecordSent increments SentTotal and the current RPS bucket.
func (m *Metrics) RecordSent() {
	m.sentTotal.Add(1)
	m.recordRps()
}

// RecordOk increments OkTotal.
func (m *Metrics) RecordOk() {
	m.okTotal.Add(1)
}

// RecordFail increments FailTotal.
func (m *Metrics) RecordFail() {
	m.failTotal.Add(1)
}

// RecordReadOk increments the ok counter for the given RPC method.
func (m *Metrics) RecordReadOk(method string) {
	m.readCounter(m.readOk, &m.readMu, method).Add(1)
}

// RecordReadFail increments the fail counter for the given RPC method.
func (m *Metrics) RecordReadFail(method string) {
	m.readCounter(m.readFail, &m.readMu, method).Add(1)
}

// readCounter returns the atomic counter for a method, creating it if needed.
func (m *Metrics) readCounter(table map[string]*atomic.Uint64, mu *sync.RWMutex, method string) *atomic.Uint64 {
	mu.RLock()
	c := table[method]
	mu.RUnlock()
	if c != nil {
		return c
	}
	mu.Lock()
	defer mu.Unlock()
	if c = table[method]; c != nil {
		return c
	}
	c = new(atomic.Uint64)
	table[method] = c
	return c
}

// recordRps writes into the current 100 ms bucket.
func (m *Metrics) recordRps() {
	nowMs := time.Now().UnixNano() / int64(time.Millisecond)
	currentEpoch := nowMs / rpsBucketMs
	idx := int(currentEpoch % rpsNumBuckets)

	m.mu.Lock()
	b := &m.buckets[idx]
	if b.timestampMs != currentEpoch {
		b.timestampMs = currentEpoch
		b.count.Store(0)
	}
	m.mu.Unlock()

	b.count.Add(1)
}

// Snapshot returns a consistent point-in-time view of all metrics.
func (m *Metrics) Snapshot() Snapshot {
	s := Snapshot{
		SentTotal: m.sentTotal.Load(),
		OkTotal:   m.okTotal.Load(),
		FailTotal: m.failTotal.Load(),
	}

	nowMs := time.Now().UnixNano() / int64(time.Millisecond)
	cutoffEpoch := (nowMs / rpsBucketMs) - rpsNumBuckets + 1

	m.mu.Lock()
	var totalCount uint64
	var minEpoch, maxEpoch int64
	first := true
	for i := range m.buckets {
		epoch := m.buckets[i].timestampMs
		if epoch < cutoffEpoch {
			continue
		}
		cnt := m.buckets[i].count.Load()
		totalCount += cnt
		if first {
			minEpoch = epoch
			maxEpoch = epoch
			first = false
		} else {
			if epoch < minEpoch {
				minEpoch = epoch
			}
			if epoch > maxEpoch {
				maxEpoch = epoch
			}
		}
	}
	m.mu.Unlock()

	if totalCount > 0 {
		spanMs := float64((maxEpoch - minEpoch + 1) * rpsBucketMs)
		spanS := spanMs / 1000.0
		if spanS < 0.1 {
			spanS = 0.1
		}
		if spanS > 1.0 {
			spanS = 1.0
		}
		s.RpsNow = float64(totalCount) / spanS
	}

	m.mu.Lock()
	if s.RpsNow > m.peakRps {
		m.peakRps = s.RpsNow
	}
	s.RpsPeak = m.peakRps
	m.mu.Unlock()

	elapsed := time.Since(m.startedAt).Seconds()
	if elapsed > 0 {
		s.RpsAvg = float64(s.SentTotal) / elapsed
	}

	m.readMu.RLock()
	s.ReadCalls = make(map[string]uint64, len(m.readOk))
	for k, v := range m.readOk {
		s.ReadCalls[k] = v.Load()
	}
	s.ReadFails = make(map[string]uint64, len(m.readFail))
	for k, v := range m.readFail {
		s.ReadFails[k] = v.Load()
	}
	m.readMu.RUnlock()

	return s
}

// Snapshot is a point-in-time view of Metrics.
type Snapshot struct {
	SentTotal uint64
	OkTotal   uint64
	FailTotal uint64
	RpsNow    float64           // sliding 1 s window
	RpsAvg    float64           // SentTotal / elapsed-since-New
	RpsPeak   float64           // max RpsNow observed across prior Snapshot calls
	ReadCalls map[string]uint64 // ok per method
	ReadFails map[string]uint64 // fail per method
}

// SuccessRate returns OkTotal / (OkTotal+FailTotal) * 100. Returns NaN when
// no tx has completed yet so callers can choose how to display the empty state.
func (s Snapshot) SuccessRate() float64 {
	done := s.OkTotal + s.FailTotal
	if done == 0 {
		return math.NaN()
	}
	return float64(s.OkTotal) / float64(done) * 100
}
