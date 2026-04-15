// Package singletui provides a live progress bar for the single-wallet tx loop.
//
// Render format:
//
//	{label} ({progress}) |{bar}| {elapsed} | {avg} | {eta} |
//
// Example (count mode):
//
//	0x4337..BA3a (2/30) |██████████████████████████████| 2.0s | 12.0s | 6m 0s |
package singletui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/mattn/go-isatty"
)

// Metrics is the read-only view of single-mode counters.
//
// CurrentTaskElapsed returns how long the currently-in-flight task has been
// running (0 when idle between tasks). The reporter shows this as "current
// task time"; it resets to 0 each time a receipt is observed (waitForReceipt
// true) or each time a SendTransaction returns (waitForReceipt false).
type Metrics interface {
	Sent() uint64
	Ok() uint64
	Fail() uint64
	CurrentTaskElapsed() time.Duration
}

// Reporter controls the lifecycle of the progress display.
type Reporter interface {
	Start(ctx context.Context) error
	Stop()
	Wait()
}

// Config picks the display mode and behaviour of the progress bar.
//
//	total=0                 → indeterminate (spinner)
//	total>0, timeMode=false → counter mode, fill = Sent() / total
//	total>0, timeMode=true  → time mode, fill = elapsed_ms / total
type Config struct {
	Label          string
	Total          int64
	TimeMode       bool
	RefreshMs      int
	WaitForReceipt bool // controls avg denominator: true→ok, false→sent
	Writer         io.Writer
}

const barWidth = 30

// isTerminal is a package-level variable so tests can override it.
var isTerminal = func(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return isatty.IsTerminal(f.Fd())
	}
	return false
}

// New creates a Reporter. If the writer is not a TTY, it returns a no-op reporter.
func New(cfg Config, m Metrics) Reporter {
	if cfg.Writer == nil {
		cfg.Writer = os.Stderr
	}
	if cfg.RefreshMs <= 0 {
		cfg.RefreshMs = 100
	}
	if !isTerminal(cfg.Writer) {
		return &noopReporter{}
	}
	return &barReporter{cfg: cfg, m: m}
}

// ShortAddress returns a condensed address form like "0x4337..BA3a".
func ShortAddress(addr common.Address) string {
	hex := addr.Hex()
	if len(hex) < 10 {
		return hex
	}
	return hex[:6] + ".." + hex[len(hex)-4:]
}

// ── noopReporter ──────────────────────────────────────────────────────────────

type noopReporter struct{}

func (n *noopReporter) Start(_ context.Context) error { return nil }
func (n *noopReporter) Stop()                         {}
func (n *noopReporter) Wait()                         {}

// ── barReporter ───────────────────────────────────────────────────────────────

type barReporter struct {
	cfg   Config
	m     Metrics
	done  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup
	start time.Time
}

func (r *barReporter) Start(ctx context.Context) error {
	r.done = make(chan struct{})
	r.start = time.Now()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(time.Duration(r.cfg.RefreshMs) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.render()
			case <-r.done:
				r.render()
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	return nil
}

func (r *barReporter) Stop() {
	r.once.Do(func() { close(r.done) })
}

func (r *barReporter) Wait() {
	r.wg.Wait()
	fmt.Fprintln(r.cfg.Writer) // newline after the last in-place render
}

func (r *barReporter) render() {
	sent := r.m.Sent()
	ok := r.m.Ok()
	elapsed := time.Since(r.start)

	denom := sent
	if r.cfg.WaitForReceipt {
		denom = ok
	}

	progStr, ratio, remaining := r.computeProgress(sent, elapsed)
	bar := renderBar(ratio, barWidth)
	taskStr := formatDuration(r.m.CurrentTaskElapsed())

	avgStr := "—"
	etaStr := "—"
	if denom > 0 {
		avg := elapsed / time.Duration(denom)
		avgStr = formatDuration(avg)
		switch {
		case r.cfg.TimeMode:
			etaStr = formatDuration(remaining)
		case r.cfg.Total > 0:
			rem := r.cfg.Total - int64(sent)
			if rem < 0 {
				rem = 0
			}
			etaStr = formatDuration(time.Duration(rem) * avg)
		}
	} else if r.cfg.TimeMode {
		etaStr = formatDuration(remaining)
	}

	line := fmt.Sprintf("%s %s |%s| %s | %s | %s |",
		r.cfg.Label, progStr, bar, taskStr, avgStr, etaStr)
	fmt.Fprintf(r.cfg.Writer, "\r\x1b[K%s", line)
}

// computeProgress returns the "(x/y)" string, the bar fill ratio [0,1], and
// the remaining duration (only meaningful in time mode).
func (r *barReporter) computeProgress(sent uint64, elapsed time.Duration) (string, float64, time.Duration) {
	switch {
	case r.cfg.Total == 0:
		// indeterminate — no total, no fill
		return fmt.Sprintf("(%d)", sent), 0, 0
	case r.cfg.TimeMode:
		totalDur := time.Duration(r.cfg.Total) * time.Millisecond
		remaining := totalDur - elapsed
		if remaining < 0 {
			remaining = 0
		}
		var ratio float64
		if totalDur > 0 {
			ratio = float64(elapsed) / float64(totalDur)
		}
		return fmt.Sprintf("(%s/%s)", formatDuration(elapsed), formatDuration(totalDur)), clamp01(ratio), remaining
	default:
		var ratio float64
		if r.cfg.Total > 0 {
			ratio = float64(sent) / float64(r.cfg.Total)
		}
		return fmt.Sprintf("(%d/%d)", sent, r.cfg.Total), clamp01(ratio), 0
	}
}

func renderBar(ratio float64, width int) string {
	filled := int(ratio * float64(width))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat(" ", width-filled)
}

func clamp01(x float64) float64 {
	switch {
	case x < 0:
		return 0
	case x > 1:
		return 1
	default:
		return x
	}
}

// formatDuration renders durations like "2.0s", "12.5s", "6m 0s", "1h 5m".
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := d.Seconds()
	switch {
	case secs < 60:
		return fmt.Sprintf("%.1fs", secs)
	case secs < 3600:
		m := int(secs) / 60
		s := int(secs) % 60
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		h := int(secs) / 3600
		m := (int(secs) % 3600) / 60
		return fmt.Sprintf("%dh %dm", h, m)
	}
}
