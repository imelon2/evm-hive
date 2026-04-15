package runner

import "github.com/danal/evm-hive/internal/metrics"

// Metrics is an alias for metrics.Metrics so that existing callers of
// runner.NewMetrics / runner.Snapshot continue to compile unchanged.
type Metrics = metrics.Metrics

// Snapshot is an alias for metrics.Snapshot so that tui.Output.FinalSummary
// and other callers continue to accept runner.Snapshot.
type Snapshot = metrics.Snapshot

// NewMetrics constructs a zero-value Metrics ready for use.
func NewMetrics() *Metrics {
	return metrics.New()
}
