package tui

import (
	"context"
	"io"
	"os"

	"github.com/danal/evm-hive/internal/metrics"
	"github.com/mattn/go-isatty"
)

// Header contains static metadata displayed at the top of the TUI.
type Header struct {
	ChainID  string
	Endpoint string
	TxType   string // "eip1559" / "legacy"
	TxKind   string // eth_transfer / erc20_transfer / ...
	RateKind string // duration / count / targetRps / hybrid
	WalletN  int
}

// Output runs one of the two output modes.
// Start spawns its own goroutine(s). Wait blocks until Stop is called or ctx is done.
// FinalSummary prints a single line to stdout after the output has fully torn down.
type Output interface {
	Start(ctx context.Context) error
	Stop()
	Wait()
	FinalSummary(snap metrics.Snapshot)
}

// New chooses tty vs non-tty based on stdout and returns the corresponding Output.
// When stdout is NOT a terminal, the non-tty JSON-lines emitter is used.
// refreshMs controls the render cadence (default 500 if zero).
func New(header Header, m *metrics.Metrics, refreshMs int) Output {
	if isatty.IsTerminal(os.Stdout.Fd()) {
		return NewForTTY(header, m, refreshMs)
	}
	return NewForNDJSON(header, m, refreshMs, os.Stdout)
}

// NewForTTY creates a tview-based TUI output for terminal mode.
// Exposed for tests so we can force TTY mode.
func NewForTTY(header Header, m *metrics.Metrics, refreshMs int) Output {
	if refreshMs <= 0 {
		refreshMs = 500
	}
	return newTTYOutput(header, m, refreshMs)
}

// NewForNDJSON creates a JSON-lines emitter for non-TTY mode.
// Exposed for tests so we can force non-TTY mode with a custom writer.
func NewForNDJSON(header Header, m *metrics.Metrics, refreshMs int, w io.Writer) Output {
	if refreshMs <= 0 {
		refreshMs = 500
	}
	return newNDJSONOutput(header, m, refreshMs, w)
}
