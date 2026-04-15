// Package runnerui renders the human-readable header block printed before
// the progress bar in single/multi mode runs. Replaces timestamped log.Printf
// noise with a compact, aligned summary.
package runnerui

import (
	"fmt"
	"io"
	"math/big"
	"strings"

	"github.com/danal/evm-hive/internal/config"
)

type HeaderInfo struct {
	Mode            string // "single" | "multi"
	Endpoint        string
	ChainID         *big.Int
	ProbeTxType     string // probe result
	EffectiveTxType string // after params.txType override (may equal probe)
	WaitForReceipt  bool
	ModeSummary     string // e.g. "count=30" or "count=30 per wallet"
	Wallets         []string
}

// PrintHeader writes a multi-line human header to w. Caller chooses stderr
// (typically) so stdout stays clean for the final summary.
func PrintHeader(w io.Writer, h HeaderInfo) {
	txTypeStr := h.ProbeTxType + " (auto)"
	if h.EffectiveTxType != "" && h.EffectiveTxType != h.ProbeTxType {
		txTypeStr = h.EffectiveTxType + " (override)"
	}

	walletLine := strings.Join(h.Wallets, ", ")
	walletField := "wallet"
	if len(h.Wallets) > 1 {
		walletField = fmt.Sprintf("wallets (%d)", len(h.Wallets))
		if len(h.Wallets) > 6 {
			walletLine = strings.Join(h.Wallets[:3], ", ") + ", ..., " + strings.Join(h.Wallets[len(h.Wallets)-3:], ", ")
		}
	}

	fmt.Fprintf(w, "evm-hive %s\n", h.Mode)
	fmt.Fprintf(w, "  endpoint:  %s   chainID: %s\n", h.Endpoint, h.ChainID.String())
	fmt.Fprintf(w, "  txType:    %s   waitForReceipt: %v\n", txTypeStr, h.WaitForReceipt)
	fmt.Fprintf(w, "  mode:      %s\n", h.ModeSummary)
	fmt.Fprintf(w, "  %s: %s\n\n", walletField, walletLine)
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
	default:
		return r.Kind
	}
}
