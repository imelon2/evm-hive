// Package runnerui renders the human-readable header block printed before
// the progress bar in single/multi mode runs. Replaces timestamped log.Printf
// noise with a compact, aligned summary.
package runnerui

import (
	"fmt"
	"io"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/metrics"
	"github.com/danal/evm-hive/internal/sender"
)

var (
	headerTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	headerLabel  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	headerValue  = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	headerDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	headerOk     = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	headerWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	headerBorder = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
)

type HeaderInfo struct {
	Mode             string // "single" | "multi"
	Endpoint         string
	ChainID          *big.Int
	ProbeTxType      string // probe result
	EffectiveTxType  string // after params.txType override (may equal probe)
	WaitForReceipt   bool
	ReceiptTimeoutMs int
	ReceiptPollMs    int
	ModeSummary      string // e.g. "count=30" or "count=30 per wallet"
	Wallets          []string
}

// ChainName maps a chainID to a short human label. Returns "unknown" when
// the chainID is nil or not in the recognised set.
func ChainName(chainID *big.Int) string {
	if chainID == nil {
		return "unknown"
	}
	switch chainID.Int64() {
	case 1:
		return "mainnet"
	case 5:
		return "goerli"
	case 17000:
		return "holesky"
	case 11155111:
		return "sepolia"
	case 31337:
		return "anvil"
	case 1337:
		return "local"
	default:
		return "unknown"
	}
}

// PrintHeader writes a styled header block to w.
func PrintHeader(w io.Writer, h HeaderInfo) {
	txTypeStr := h.ProbeTxType + " (auto)"
	if h.EffectiveTxType != "" && h.EffectiveTxType != h.ProbeTxType {
		txTypeStr = h.EffectiveTxType + " (override)"
	}

	walletLine := strings.Join(h.Wallets, ", ")
	walletField := "wallet"
	if len(h.Wallets) > 1 {
		walletField = fmt.Sprintf("wallets(%d)", len(h.Wallets))
		if len(h.Wallets) > 6 {
			walletLine = strings.Join(h.Wallets[:3], ", ") + ", ..., " + strings.Join(h.Wallets[len(h.Wallets)-3:], ", ")
		}
	}

	receiptStr := headerDim.Render("off")
	if h.WaitForReceipt {
		receiptStr = headerOk.Render("on") + headerDim.Render(fmt.Sprintf(" (%dms timeout, %dms poll)", h.ReceiptTimeoutMs, h.ReceiptPollMs))
	}

	chainName := ChainName(h.ChainID)
	chainStr := fmt.Sprintf("%s (%s)", h.ChainID.String(), chainName)

	rule := headerBorder.Render(strings.Repeat("─", 60))
	pipe := headerDim.Render(" │ ")

	fmt.Fprintf(w, "\033[2J\033[H")
	fmt.Fprintf(w, "\n")
	fmt.Fprintf(w, " %s %s\n", headerTitle.Render("⬡ evm-hive"), headerTitle.Render(h.Mode))
	fmt.Fprintf(w, "%s\n", rule)
	fmt.Fprintf(w, " %s %s%s%s %s\n",
		headerLabel.Render("Endpoint"), headerValue.Render(h.Endpoint),
		pipe,
		headerLabel.Render("Chain"), headerValue.Render(chainStr))
	fmt.Fprintf(w, " %s   %s%s%s %s\n",
		headerLabel.Render("TxType"), headerValue.Render(txTypeStr),
		pipe,
		headerLabel.Render("Receipt"), receiptStr)
	fmt.Fprintf(w, " %s     %s\n",
		headerLabel.Render("Mode"), headerValue.Render(h.ModeSummary))
	fmt.Fprintf(w, " %s  %s\n",
		headerLabel.Render(walletField), headerDim.Render(walletLine))
	fmt.Fprintf(w, "%s\n\n", rule)
}

// SummaryInfo holds data for the structured exit summary.
type SummaryInfo struct {
	Mode       string // "single" | "multi"
	Wallets    int    // wallet count (multi only)
	Snap       metrics.Snapshot
	LatSnap    latency.Snapshot
	ChainState *sender.ChainState
	Elapsed    time.Duration
	// Reason: "completed" (natural end) | "interrupted" (SIGINT/SIGTERM) |
	// "receipt-timeout" | "drain-timeout" | ""
	Reason string
}

// padLabel right-pads s with spaces to the fixed summary label width.
func padLabel(s string) string {
	const w = 8
	if len(s) >= w {
		return s
	}
	return s + strings.Repeat(" ", w-len(s))
}

// PrintSummary writes a styled exit summary to w.
func PrintSummary(w io.Writer, s SummaryInfo) {
	rule := headerBorder.Render(strings.Repeat("─", 60))
	pipe := headerDim.Render(" │ ")

	successStr := headerDim.Render("--.--%")
	if sr := s.Snap.SuccessRate(); !math.IsNaN(sr) {
		style := headerOk
		if sr < 95 {
			style = headerWarn
		}
		if sr < 80 {
			style = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
		}
		successStr = style.Render(fmt.Sprintf("%.2f%%", sr))
	}

	failStr := headerDim.Render(fmt.Sprintf("%d", s.Snap.FailTotal))
	if s.Snap.FailTotal > 0 {
		failStr = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(fmt.Sprintf("%d", s.Snap.FailTotal))
	}

	// Title line with reason
	title := "⬡ Summary"
	reasonStr := ""
	if s.Reason != "" {
		reasonStyle := headerOk
		switch s.Reason {
		case "interrupted", "receipt-timeout", "drain-timeout":
			reasonStyle = headerWarn
		}
		reasonStr = headerDim.Render(" — ") + reasonStyle.Render(s.Reason)
	}

	fmt.Fprintf(w, "\n%s\n", rule)
	fmt.Fprintf(w, " %s%s\n", headerTitle.Render(title), reasonStr)
	fmt.Fprintf(w, "%s\n", rule)

	// Main counts — fixed 8-char label column so values align vertically.
	modeLabel := s.Mode
	if s.Mode == "multi" {
		modeLabel = fmt.Sprintf("%s (%d wallets)", s.Mode, s.Wallets)
	}
	fmt.Fprintf(w, " %s%s%s%s\n",
		headerLabel.Render(padLabel("Mode")), headerValue.Render(modeLabel),
		pipe,
		headerLabel.Render("Elapsed")+" "+headerValue.Render(formatDurationCompact(s.Elapsed)))

	fmt.Fprintf(w, " %s%s %s%s%s %s%s%s %s%s%s %s\n",
		headerLabel.Render(padLabel("TX")),
		headerLabel.Render("sent"), headerValue.Render(fmt.Sprintf("%d", s.Snap.SentTotal)),
		pipe,
		headerLabel.Render("ok"), headerOk.Render(fmt.Sprintf("%d", s.Snap.OkTotal)),
		pipe,
		headerLabel.Render("fail"), failStr,
		pipe,
		headerLabel.Render("success"), successStr)

	fmt.Fprintf(w, " %s%s %s%s%s %s\n",
		headerLabel.Render(padLabel("RPS")),
		headerLabel.Render("avg"), headerValue.Render(fmt.Sprintf("%.2f", s.Snap.RpsAvg)),
		pipe,
		headerLabel.Render("peak"), headerValue.Render(fmt.Sprintf("%.2f", s.Snap.RpsPeak)))

	if s.LatSnap.Count > 0 {
		fmt.Fprintf(w, " %s%s %s%s%s %s%s%s %s%s%d samples\n",
			headerLabel.Render(padLabel("Latency")),
			headerLabel.Render("p50"), headerValue.Render(formatDurationCompact(s.LatSnap.P50)),
			pipe,
			headerLabel.Render("p95"), headerValue.Render(formatDurationCompact(s.LatSnap.P95)),
			pipe,
			headerLabel.Render("max"), headerValue.Render(formatDurationCompact(s.LatSnap.Max)),
			pipe,
			s.LatSnap.Count)
	}

	if s.ChainState != nil {
		if h := s.ChainState.Head(); h != nil {
			fmt.Fprintf(w, " %s#%s %s\n",
				headerLabel.Render(padLabel("Chain")),
				headerValue.Render(h.Number.String()),
				headerDim.Render("(age="+formatDurationCompact(s.ChainState.LastFetchAge())+")"))
		}
	}

	fmt.Fprintf(w, "%s\n", rule)
}

func formatDurationCompact(d time.Duration) string {
	d = d.Round(time.Millisecond)
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	secs := d.Seconds()
	if secs < 60 {
		return fmt.Sprintf("%.1fs", secs)
	}
	if secs < 3600 {
		return fmt.Sprintf("%dm %ds", int(secs)/60, int(secs)%60)
	}
	return fmt.Sprintf("%dh %dm", int(secs)/3600, (int(secs)%3600)/60)
}

// EffectiveTxType returns the override from params.txType if set, else the probe result.
func EffectiveTxType(params map[string]any, probe string) string {
	if v, ok := params["txType"]; ok {
		if s, ok2 := v.(string); ok2 && s != "" {
			return s
		}
	}
	return probe
}

// RateModeSummary formats a RateModeConfig as a short string: "count=30",
// "duration=10s", "targetRps=100", "targetRps=100 for 10s".
func RateModeSummary(r config.RateModeConfig) string {
	switch r.Kind {
	case "count":
		return fmt.Sprintf("count=%d", r.Count)
	case "duration":
		return fmt.Sprintf("duration=%ds", r.DurationMs/1000)
	case "targetRps":
		return fmt.Sprintf("targetRps=%d", r.TargetRps)
	case "hybrid":
		return fmt.Sprintf("targetRps=%d for %ds", r.TargetRps, r.DurationMs/1000)
	case "interval":
		if r.IntervalMs%1000 == 0 {
			return fmt.Sprintf("interval=%ds", r.IntervalMs/1000)
		}
		return fmt.Sprintf("interval=%dms", r.IntervalMs)
	default:
		return r.Kind
	}
}
