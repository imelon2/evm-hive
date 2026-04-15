package singletui

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// fakeMetrics is a test-only Metrics implementation.
type fakeMetrics struct {
	sent      atomic.Uint64
	ok        atomic.Uint64
	fail      atomic.Uint64
	taskStart atomic.Int64
}

func (f *fakeMetrics) Sent() uint64 { return f.sent.Load() }
func (f *fakeMetrics) Ok() uint64   { return f.ok.Load() }
func (f *fakeMetrics) Fail() uint64 { return f.fail.Load() }
func (f *fakeMetrics) CurrentTaskElapsed() time.Duration {
	ns := f.taskStart.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

func (f *fakeMetrics) setSent(v uint64) { f.sent.Store(v) }

func TestShortAddress(t *testing.T) {
	addr := common.HexToAddress("0x4337E2176caca2eead8Da81046eB7be30B12BA3a")
	got := ShortAddress(addr)
	want := "0x4337..BA3a"
	if got != want {
		t.Errorf("ShortAddress() = %q, want %q", got, want)
	}
}

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{2 * time.Second, "2.0s"},
		{12500 * time.Millisecond, "12.5s"},
		{6 * time.Minute, "6m 0s"},
		{65 * time.Second, "1m 5s"},
		{3700 * time.Second, "1h 1m"},
	}
	for _, c := range cases {
		if got := formatDuration(c.d); got != c.want {
			t.Errorf("formatDuration(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestProgress_CounterMode(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	m := &fakeMetrics{}
	buf := &bytes.Buffer{}
	r := New(Config{
		Label:     "test-label",
		Total:     10,
		TimeMode:  false,
		RefreshMs: 20,
		Writer:    buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// increment counters over time
	for i := uint64(1); i <= 5; i++ {
		m.setSent(i)
		time.Sleep(40 * time.Millisecond)
	}

	r.Stop()
	r.Wait()

	out := buf.String()
	if out == "" {
		t.Error("expected non-empty output for counter mode")
	}
	// Should contain the label and avg=
	if !strings.Contains(out, "test-label") {
		t.Errorf("output missing label %q, got: %q", "test-label", out)
	}
	if !strings.Contains(out, "|") {
		t.Errorf("output missing bar delimiter, got: %q", out)
	}
}

func TestProgress_TimeMode(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	m := &fakeMetrics{}
	buf := &bytes.Buffer{}
	r := New(Config{
		Label:     "time-label",
		Total:     500, // 500ms
		TimeMode:  true,
		RefreshMs: 20,
		Writer:    buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	time.Sleep(250 * time.Millisecond)
	m.setSent(5)

	r.Stop()
	r.Wait()

	out := buf.String()
	if out == "" {
		t.Error("expected non-empty output for time mode")
	}
	if !strings.Contains(out, "time-label") {
		t.Errorf("output missing label, got: %q", out)
	}
}

func TestProgress_IndeterminateMode(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	m := &fakeMetrics{}
	buf := &bytes.Buffer{}
	r := New(Config{
		Label:     "spin-label",
		Total:     0, // indeterminate
		RefreshMs: 20,
		Writer:    buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	m.setSent(3)
	time.Sleep(150 * time.Millisecond)

	r.Stop()
	r.Wait()

	out := buf.String()
	if out == "" {
		t.Error("expected non-empty output for indeterminate mode")
	}
	if !strings.Contains(out, "spin-label") {
		t.Errorf("output missing label, got: %q", out)
	}
}

func TestProgress_NonTTY_NoOp(t *testing.T) {
	// do NOT override isTerminal — buf is not a *os.File so isTerminal returns false
	m := &fakeMetrics{}
	buf := &bytes.Buffer{}
	r := New(Config{
		Label:     "noop-label",
		Total:     10,
		RefreshMs: 20,
		Writer:    buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	m.setSent(5)
	time.Sleep(100 * time.Millisecond)
	r.Stop()
	r.Wait()

	if buf.Len() != 0 {
		t.Errorf("expected empty buffer for non-TTY, got %d bytes: %q", buf.Len(), buf.String())
	}
}

func TestProgress_StopIdempotent(t *testing.T) {
	orig := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	defer func() { isTerminal = orig }()

	m := &fakeMetrics{}
	buf := &bytes.Buffer{}
	r := New(Config{
		Label:     "idempotent",
		Total:     10,
		RefreshMs: 20,
		Writer:    buf,
	}, m)

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Two Stop calls must not panic
	r.Stop()
	r.Stop()
	r.Wait()
}
