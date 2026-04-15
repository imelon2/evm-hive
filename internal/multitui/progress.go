// Package multitui provides an in-place multi-bar progress display for the
// multi-wallet tx loop.
//
// Layout (keyCount=3 example):
//
//	multi(3) (90/150) |██████████████████████████████| 0.5s | 0.2s | 1.0s |
//	  0x1234..5678 (30/50) |██████████████████████████████| 0.5s | 0.2s | 1.0s |
//	  0xabcd..ef01 (30/50) |██████████████████████████████| 0.5s | 0.2s | 1.0s |
//	  0xdead..beef (30/50) |██████████████████████████████| 0.5s | 0.2s | 1.0s |
package multitui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-isatty"
)

// Metrics is the read-only view of multi-mode counters.
type Metrics interface {
	Count() int
	Aggregate() (sent, ok, fail uint64, maxTaskElapsed time.Duration)
	WalletView(i int) (label string, sent, ok, fail uint64, taskElapsed time.Duration)
}

// Reporter controls the lifecycle of the progress display.
type Reporter interface {
	Start(ctx context.Context) error
	Stop()
	Wait()
}

// Config picks the display mode and behaviour of the multi-bar progress display.
type Config struct {
	KeyCount       int
	Labels         []string
	TotalPerWallet int64 // count mode: count per wallet; time mode: durationMs; 0 = indeterminate
	TimeMode       bool
	RefreshMs      int
	WaitForReceipt bool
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
	return &multiReporter{cfg: cfg, m: m}
}

// ── noopReporter ──────────────────────────────────────────────────────────────

type noopReporter struct{}

func (n *noopReporter) Start(_ context.Context) error { return nil }
func (n *noopReporter) Stop()                         {}
func (n *noopReporter) Wait()                         {}

// ── multiReporter ─────────────────────────────────────────────────────────────

type multiReporter struct {
	cfg       Config
	m         Metrics
	done      chan struct{}
	once      sync.Once
	wg        sync.WaitGroup
	start     time.Time
	lineCount int // number of lines printed on last render
}

func (r *multiReporter) Start(ctx context.Context) error {
	r.done = make(chan struct{})
	r.start = time.Now()
	r.lineCount = 0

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

func (r *multiReporter) Stop() {
	r.once.Do(func() { close(r.done) })
}

func (r *multiReporter) Wait() {
	r.wg.Wait()
	fmt.Fprintln(r.cfg.Writer) // newline after the last in-place render
}

// visibleRows returns the indices of wallet rows to display.
// If keyCount <= 5, returns 0..keyCount-1.
// If keyCount >= 6, returns [0,1,2, -1 (ellipsis), N-3, N-2, N-1].
// -1 signals the ellipsis row.
func visibleRows(keyCount int) []int {
	if keyCount <= 5 {
		rows := make([]int, keyCount)
		for i := range rows {
			rows[i] = i
		}
		return rows
	}
	// top 3, ellipsis (-1), bottom 3
	rows := make([]int, 0, 7)
	rows = append(rows, 0, 1, 2)
	rows = append(rows, -1)
	rows = append(rows, keyCount-3, keyCount-2, keyCount-1)
	return rows
}

func (r *multiReporter) render() {
	elapsed := time.Since(r.start)
	k := r.cfg.KeyCount

	// Build all lines.
	lines := make([]string, 0, 1+k)

	// Aggregate row.
	aggSent, _, _, maxTaskElapsed := r.m.Aggregate()
	aggTotal := int64(k) * r.cfg.TotalPerWallet
	aggProgStr, aggRatio, aggRemaining := computeProgress(aggSent, elapsed, aggTotal, r.cfg.TimeMode)
	aggBar := renderBar(aggRatio, barWidth)
	aggTaskStr := formatDuration(maxTaskElapsed)
	aggAvgStr, aggEtaStr := computeAvgEta(aggSent, elapsed, aggTotal, aggRemaining, r.cfg.TimeMode)
	aggLabel := fmt.Sprintf("multi(%d)", k)
	lines = append(lines, fmt.Sprintf("%s %s |%s| %s | %s | %s |",
		aggLabel, aggProgStr, aggBar, aggTaskStr, aggAvgStr, aggEtaStr))

	// Per-wallet rows.
	rows := visibleRows(k)
	for _, idx := range rows {
		if idx < 0 {
			// Ellipsis row.
			lines = append(lines, "  ...")
			continue
		}
		label, sent, _, _, taskElapsed := r.m.WalletView(idx)
		progStr, ratio, remaining := computeProgress(sent, elapsed, r.cfg.TotalPerWallet, r.cfg.TimeMode)
		bar := renderBar(ratio, barWidth)
		taskStr := formatDuration(taskElapsed)
		avgStr, etaStr := computeAvgEta(sent, elapsed, r.cfg.TotalPerWallet, remaining, r.cfg.TimeMode)
		lines = append(lines, fmt.Sprintf("  %s %s |%s| %s | %s | %s |",
			label, progStr, bar, taskStr, avgStr, etaStr))
	}

	w := r.cfg.Writer
	if r.lineCount > 0 {
		// Move cursor up lineCount lines.
		fmt.Fprintf(w, "\x1b[%dA", r.lineCount)
	}
	for _, line := range lines {
		fmt.Fprintf(w, "\r\x1b[K%s\n", line)
	}
	r.lineCount = len(lines)
}

// computeProgress returns progress string, fill ratio [0,1], and remaining duration.
func computeProgress(sent uint64, elapsed time.Duration, total int64, timeMode bool) (string, float64, time.Duration) {
	switch {
	case total == 0:
		return fmt.Sprintf("(%d)", sent), 0, 0
	case timeMode:
		totalDur := time.Duration(total) * time.Millisecond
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
		if total > 0 {
			ratio = float64(sent) / float64(total)
		}
		return fmt.Sprintf("(%d/%d)", sent, total), clamp01(ratio), 0
	}
}

// computeAvgEta returns the avg-per-tx and ETA strings derived from sent/elapsed.
// Uses sent as the divisor (not ok) — single-mode style waitForReceipt vs not
// doesn't differ here because the caller passes in the appropriate counter.
func computeAvgEta(sent uint64, elapsed time.Duration, total int64, remaining time.Duration, timeMode bool) (avgStr, etaStr string) {
	avgStr, etaStr = "—", "—"
	if sent == 0 {
		if timeMode && total > 0 {
			etaStr = formatDuration(remaining)
		}
		return
	}
	avg := elapsed / time.Duration(sent)
	avgStr = formatDuration(avg)
	switch {
	case timeMode:
		etaStr = formatDuration(remaining)
	case total > 0:
		rem := total - int64(sent)
		if rem < 0 {
			rem = 0
		}
		etaStr = formatDuration(time.Duration(rem) * avg)
	}
	return
}

func renderBar(ratio float64, width int) string {
	filled := int(ratio * float64(width))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat(" ", width-filled)
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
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
