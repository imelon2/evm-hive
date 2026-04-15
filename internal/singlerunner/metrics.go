package singlerunner

import (
	"sync/atomic"
	"time"
)

// singleMetrics is a minimal sender.SenderMetrics implementation for single mode.
// It also tracks the start time of the currently-in-flight task so the progress
// reporter can show "time spent on the current tx". On RecordSent we stamp the
// start; on RecordOk/RecordFail we clear it (0 = idle between tasks).
type singleMetrics struct {
	sent      atomic.Uint64
	ok        atomic.Uint64
	fail      atomic.Uint64
	taskStart atomic.Int64 // unix nanos of the current in-flight task; 0 = idle
}

func newSingleMetrics() *singleMetrics {
	return &singleMetrics{}
}

func (m *singleMetrics) RecordSent() {
	m.sent.Add(1)
	m.taskStart.Store(time.Now().UnixNano())
}

func (m *singleMetrics) RecordOk() {
	m.ok.Add(1)
	m.taskStart.Store(0)
}

func (m *singleMetrics) RecordFail() {
	m.fail.Add(1)
	m.taskStart.Store(0)
}

func (m *singleMetrics) Sent() uint64 { return m.sent.Load() }
func (m *singleMetrics) Ok() uint64   { return m.ok.Load() }
func (m *singleMetrics) Fail() uint64 { return m.fail.Load() }

// CurrentTaskElapsed returns how long the currently-in-flight task has been
// running. Returns 0 when no task is in flight (idle between tasks).
func (m *singleMetrics) CurrentTaskElapsed() time.Duration {
	ns := m.taskStart.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}
