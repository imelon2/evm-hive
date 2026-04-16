// Package teatui renders the live evm-hive dashboard via Bubble Tea
// (charmbracelet/bubbletea + lipgloss). It replaces the pre-Phase-B
// singletui/multitui packages with a unified Model covering both the single
// and multi subcommands.
//
// Sections rendered (top-to-bottom):
//
//	Progress  — count/time/indeterminate bar(s)
//	Stats     — RPS now/avg/peak, success%, counter totals
//	Chain     — latest block + gas hints (omitted when no ChainSource)
//	Elapsed   — elapsed + ETA
//
// The static header (endpoint/chainID/txType/...) is still printed once by
// runnerui.PrintHeader before teatui starts; teatui owns only the dynamic
// dashboard below it.
package teatui

import (
	"context"
	"io"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/danal/evm-hive/internal/events"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/metrics"
)

// Mode selects single-wallet vs multi-wallet rendering.
type Mode int

const (
	ModeSingle Mode = iota
	ModeMulti
)

// MetricsSource provides the rolling counters and rps numbers for the stats
// section. singleMetrics / MultiMetrics already satisfy this via Snapshot().
type MetricsSource interface {
	Snapshot() metrics.Snapshot
}

// SingleSource adds the single-mode per-task helpers.
type SingleSource interface {
	MetricsSource
	Sent() uint64
	CurrentTaskElapsed() time.Duration
}

// MultiSource adds multi-wallet shard views for per-wallet rows + aggregate.
type MultiSource interface {
	MetricsSource
	Count() int
	Aggregate() (sent, ok, fail uint64, maxTaskElapsed time.Duration)
	WalletView(i int) (label string, sent, ok, fail uint64, taskElapsed time.Duration)
}

// ChainSource publishes the latest chain head + gas hints. sender.ChainState
// satisfies this.
type ChainSource interface {
	Head() *types.Header
	GasTipCap() *big.Int
	GasPrice() *big.Int
	LastFetchAge() time.Duration
}

// EventSource returns the most-recent events for the feed section.
// *events.Ring satisfies this.
type EventSource interface {
	Snapshot() []events.Event
}

// LatencySource returns p50/p95/max for the latency line. *latency.Histogram
// satisfies this.
type LatencySource interface {
	Snapshot() latency.Snapshot
}

// Config configures a teatui Reporter. Total/TimeMode follow the singletui
// semantics (total=0 → indeterminate spinner, total>0 + timeMode=false →
// count, timeMode=true → time-based).
type Config struct {
	Mode           Mode
	Label          string   // used when Mode == ModeSingle
	Labels         []string // used when Mode == ModeMulti
	Total          int64    // single mode: sent target; multi mode: per-wallet
	TimeMode       bool
	RefreshMs      int
	WaitForReceipt bool
	Writer         io.Writer

	// Sources
	Single  SingleSource  // required when Mode == ModeSingle
	Multi   MultiSource   // required when Mode == ModeMulti
	Chain   ChainSource   // optional; omits chain line when nil or Head()==nil
	Events  EventSource   // optional; omits events feed when nil
	Latency LatencySource // optional; omits latency line when nil or Count==0
}

// Reporter is the lifecycle handle used by the runners. Same shape as the
// retired singletui.Reporter.
type Reporter interface {
	Start(ctx context.Context) error
	Stop()
	Wait()
}

// ShortAddress returns a condensed "0x1234..abcd" form.
func ShortAddress(addr common.Address) string {
	hex := addr.Hex()
	if len(hex) < 10 {
		return hex
	}
	return hex[:6] + ".." + hex[len(hex)-4:]
}
