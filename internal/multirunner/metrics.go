package multirunner

import (
	"sync/atomic"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
)

// walletShard holds per-wallet counters and task timing.
// RecordSent/Ok/Fail also forward to the shared aggregate metrics so the TUI's
// aggregate RPS / success rate is accurate.
type walletShard struct {
	label     string
	sent      atomic.Uint64
	ok        atomic.Uint64
	fail      atomic.Uint64
	taskStart atomic.Int64 // unix nanos; 0 = idle
	agg       *metrics.Metrics
}

func (s *walletShard) RecordSent() {
	s.sent.Add(1)
	s.taskStart.Store(time.Now().UnixNano())
	s.agg.RecordSent()
}

func (s *walletShard) RecordOk() {
	s.ok.Add(1)
	s.taskStart.Store(0)
	s.agg.RecordOk()
}

func (s *walletShard) RecordFail() {
	s.fail.Add(1)
	s.taskStart.Store(0)
	s.agg.RecordFail()
}

func (s *walletShard) taskElapsed() time.Duration {
	ns := s.taskStart.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

// MultiMetrics holds per-wallet shards + a shared aggregate metrics.Metrics.
// Aggregate values are computed on read from the shards; rps/success come from
// the shared metrics snapshot.
type MultiMetrics struct {
	wallets []*walletShard
	agg     *metrics.Metrics
}

// NewMultiMetrics creates a MultiMetrics with one shard per label.
func NewMultiMetrics(labels []string) *MultiMetrics {
	agg := metrics.New()
	shards := make([]*walletShard, len(labels))
	for i, l := range labels {
		shards[i] = &walletShard{label: l, agg: agg}
	}
	return &MultiMetrics{wallets: shards, agg: agg}
}

// Snapshot returns aggregate rps/success counters for the TUI stats line.
func (m *MultiMetrics) Snapshot() metrics.Snapshot { return m.agg.Snapshot() }

// Shard returns the per-wallet recorder at index i.
func (m *MultiMetrics) Shard(i int) *walletShard {
	return m.wallets[i]
}

// Count returns the number of wallet shards.
func (m *MultiMetrics) Count() int {
	return len(m.wallets)
}

// Aggregate returns summed sent/ok/fail and the maximum current task elapsed
// across all wallet shards.
func (m *MultiMetrics) Aggregate() (sent, ok, fail uint64, maxTaskElapsed time.Duration) {
	for _, s := range m.wallets {
		sent += s.sent.Load()
		ok += s.ok.Load()
		fail += s.fail.Load()
		if e := s.taskElapsed(); e > maxTaskElapsed {
			maxTaskElapsed = e
		}
	}
	return
}

// WalletView returns the per-wallet view at index i.
func (m *MultiMetrics) WalletView(i int) (label string, sent, ok, fail uint64, taskElapsed time.Duration) {
	s := m.wallets[i]
	return s.label, s.sent.Load(), s.ok.Load(), s.fail.Load(), s.taskElapsed()
}
