package singlerunner

import (
	"sync/atomic"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
)

// singleMetrics is a sender.SenderMetrics implementation that wraps a shared
// *metrics.Metrics so the TUI can pull rps/success data via Snapshot(). It
// also tracks the start time of the currently-in-flight task so the progress
// reporter can show "time spent on the current tx". On RecordSent we stamp
// the start; on RecordOk/RecordFail we clear it (0 = idle between tasks).
type singleMetrics struct {
	inner     *metrics.Metrics
	taskStart atomic.Int64 // unix nanos of the current in-flight task; 0 = idle
}

func newSingleMetrics() *singleMetrics {
	return &singleMetrics{inner: metrics.New()}
}

func (m *singleMetrics) RecordSent() {
	m.inner.RecordSent()
	m.taskStart.Store(time.Now().UnixNano())
}

func (m *singleMetrics) RecordOk() {
	m.inner.RecordOk()
	m.taskStart.Store(0)
}

func (m *singleMetrics) RecordFail() {
	m.inner.RecordFail()
	m.taskStart.Store(0)
}

func (m *singleMetrics) Sent() uint64 { return m.inner.Snapshot().SentTotal }
func (m *singleMetrics) Ok() uint64   { return m.inner.Snapshot().OkTotal }
func (m *singleMetrics) Fail() uint64 { return m.inner.Snapshot().FailTotal }

func (m *singleMetrics) Snapshot() metrics.Snapshot { return m.inner.Snapshot() }

// CurrentTaskElapsed returns how long the currently-in-flight task has been
// running. Returns 0 when no task is in flight (idle between tasks).
func (m *singleMetrics) CurrentTaskElapsed() time.Duration {
	ns := m.taskStart.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}
