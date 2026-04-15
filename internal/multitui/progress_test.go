package multitui

import (
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// fakeMetrics is a test-only Metrics implementation.
type fakeMetrics struct {
	count  int
	shards []*fakeShard
}

type fakeShard struct {
	label string
	sent  atomic.Uint64
}

func newFakeMetrics(labels []string) *fakeMetrics {
	shards := make([]*fakeShard, len(labels))
	for i, l := range labels {
		shards[i] = &fakeShard{label: l}
	}
	return &fakeMetrics{count: len(labels), shards: shards}
}

func (f *fakeMetrics) Count() int { return f.count }

func (f *fakeMetrics) Aggregate() (sent, ok, fail uint64, maxTaskElapsed time.Duration) {
	for _, s := range f.shards {
		sent += s.sent.Load()
	}
	return
}

func (f *fakeMetrics) WalletView(i int) (label string, sent, ok, fail uint64, taskElapsed time.Duration) {
	s := f.shards[i]
	return s.label, s.sent.Load(), 0, 0, 0
}

func TestRenderTruncation_GE6(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	const k = 10
	labels := make([]string, k)
	for i := range labels {
		labels[i] = "wallet_" + string(rune('0'+i))
	}
	m := newFakeMetrics(labels)
	buf := &bytes.Buffer{}
	r := New(Config{
		KeyCount:       k,
		Labels:         labels,
		TotalPerWallet: 100,
		RefreshMs:      10,
		Writer:         buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	r.Stop()
	r.Wait()

	out := buf.String()

	// Rows 0,1,2 must be present.
	for _, i := range []int{0, 1, 2} {
		if !containsLabel(out, labels[i]) {
			t.Errorf("output missing wallet row %d (%s)", i, labels[i])
		}
	}
	// Ellipsis must be present.
	if !bytes.Contains(buf.Bytes(), []byte("...")) {
		t.Errorf("output missing ellipsis row")
	}
	// Bottom 3 rows (7,8,9) must be present.
	for _, i := range []int{7, 8, 9} {
		if !containsLabel(out, labels[i]) {
			t.Errorf("output missing wallet row %d (%s)", i, labels[i])
		}
	}
	// Rows 3..6 must NOT appear.
	for _, i := range []int{3, 4, 5, 6} {
		if containsLabel(out, labels[i]) {
			t.Errorf("output should NOT contain wallet row %d (%s)", i, labels[i])
		}
	}
}

func TestRenderFull_LT6(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	const k = 4
	labels := make([]string, k)
	for i := range labels {
		labels[i] = "w_" + string(rune('a'+i))
	}
	m := newFakeMetrics(labels)
	buf := &bytes.Buffer{}
	r := New(Config{
		KeyCount:       k,
		Labels:         labels,
		TotalPerWallet: 50,
		RefreshMs:      10,
		Writer:         buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	r.Stop()
	r.Wait()

	out := buf.String()
	for i, l := range labels {
		if !containsLabel(out, l) {
			t.Errorf("output missing wallet row %d (%s)", i, l)
		}
	}
}

func TestNonTTY_NoOp(t *testing.T) {
	// Do NOT override isTerminal — bytes.Buffer is not a *os.File → returns false.
	m := newFakeMetrics([]string{"w0", "w1"})
	buf := &bytes.Buffer{}
	r := New(Config{
		KeyCount:       2,
		Labels:         []string{"w0", "w1"},
		TotalPerWallet: 10,
		RefreshMs:      10,
		Writer:         buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	r.Stop()
	r.Wait()

	if buf.Len() != 0 {
		t.Errorf("expected empty buffer for non-TTY, got %d bytes", buf.Len())
	}
}

func TestStopIdempotent(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	m := newFakeMetrics([]string{"w0"})
	buf := &bytes.Buffer{}
	r := New(Config{
		KeyCount:       1,
		Labels:         []string{"w0"},
		TotalPerWallet: 10,
		RefreshMs:      10,
		Writer:         buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Two Stop calls must not panic.
	r.Stop()
	r.Stop()
	r.Wait()
}

// containsLabel checks whether s contains lbl (labels may appear in ANSI-wrapped output).
func containsLabel(s, lbl string) bool {
	return len(s) > 0 && len(lbl) > 0 && bytes.Contains([]byte(s), []byte(lbl))
}
