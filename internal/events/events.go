// Package events provides a thread-safe ring buffer for the TUI's "recent
// events" feed. Producers (sender, runner) call Push; the TUI reads Snapshot
// on each tick.
package events

import (
	"sync"
	"time"
)

// Severity classifies an Event. Used by the TUI for colouring.
type Severity int

const (
	SeverityInfo Severity = iota
	SeverityWarn
	SeverityErr
)

func (s Severity) String() string {
	switch s {
	case SeverityInfo:
		return "INFO"
	case SeverityWarn:
		return "WARN"
	case SeverityErr:
		return "ERR"
	}
	return "?"
}

// Event is a single entry in the feed.
type Event struct {
	Timestamp time.Time
	Severity  Severity
	Source    string // "wallet[3]" or short address
	Message   string
}

const defaultCap = 50

// Ring is a fixed-capacity FIFO ring buffer. Push replaces the oldest entry
// when full. Snapshot returns a chronological slice (oldest → newest).
type Ring struct {
	mu    sync.Mutex
	buf   []Event // length == capacity once saturated
	cap   int
	start int  // index of oldest entry; unused until buffer saturates
	full  bool // true once the ring has wrapped
}

// NewRing constructs a Ring with the given capacity. cap <= 0 falls back to
// the package default.
func NewRing(capacity int) *Ring {
	if capacity <= 0 {
		capacity = defaultCap
	}
	return &Ring{buf: make([]Event, 0, capacity), cap: capacity}
}

// Push appends e, evicting the oldest entry when at capacity.
func (r *Ring) Push(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		r.buf = append(r.buf, e)
		if len(r.buf) == r.cap {
			r.full = true
		}
		return
	}
	r.buf[r.start] = e
	r.start = (r.start + 1) % r.cap
}

// Snapshot returns the current events in oldest→newest order.
func (r *Ring) Snapshot() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		out := make([]Event, len(r.buf))
		copy(out, r.buf)
		return out
	}
	out := make([]Event, r.cap)
	copy(out, r.buf[r.start:])
	copy(out[r.cap-r.start:], r.buf[:r.start])
	return out
}
