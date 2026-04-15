package multirunner

import (
	"sync/atomic"
	"time"
)

// walletShard holds per-wallet counters and task timing.
// It implements sender.SenderMetrics.
type walletShard struct {
	label     string
	sent      atomic.Uint64
	ok        atomic.Uint64
	fail      atomic.Uint64
	taskStart atomic.Int64 // unix nanos; 0 = idle
}

func (s *walletShard) RecordSent() {
	s.sent.Add(1)
	s.taskStart.Store(time.Now().UnixNano())
}

func (s *walletShard) RecordOk() {
	s.ok.Add(1)
	s.taskStart.Store(0)
}

func (s *walletShard) RecordFail() {
	s.fail.Add(1)
	s.taskStart.Store(0)
}

func (s *walletShard) taskElapsed() time.Duration {
	ns := s.taskStart.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

// MultiMetrics holds per-wallet shards; aggregate values are computed on read.
type MultiMetrics struct {
	wallets []*walletShard
}

// NewMultiMetrics creates a MultiMetrics with one shard per label.
func NewMultiMetrics(labels []string) *MultiMetrics {
	shards := make([]*walletShard, len(labels))
	for i, l := range labels {
		shards[i] = &walletShard{label: l}
	}
	return &MultiMetrics{wallets: shards}
}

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
