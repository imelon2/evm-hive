// Package multirunner implements the multi-wallet tx loop for evm-hive multi.
package multirunner

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	"golang.org/x/sync/errgroup"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/events"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/rate"
	"github.com/danal/evm-hive/internal/runnerui"
	"github.com/danal/evm-hive/internal/sender"
	"github.com/danal/evm-hive/internal/teatui"
	"github.com/danal/evm-hive/internal/transport"
	"github.com/danal/evm-hive/internal/txlog"
	"github.com/danal/evm-hive/internal/wallet"
)

// WiringPhases returns the ordered list of phase names that Run executes.
// Exported for tests.
func WiringPhases() []string {
	return wiringPhases
}

var wiringPhases = []string{
	"validate multi config",
	"load private keys",
	"dial sender RPC",
	"chain ID",
	"probe 1559",
	"init nonce trackers",
	"build tx builders",
	"build governors",
	"build metrics",
	"start progress reporter",
	"start sender loops",
	"watcher + wait for stop",
	"drain",
	"print summary",
}

// Run executes the multi-wallet tx loop described by cfg.TxModes.Multi.
// It prints a final summary line to stdout on completion.
// logger may be nil; when non-nil every tx is recorded to the log file.
func Run(ctx context.Context, cfg *config.Config, logger *txlog.Logger) error {
	return run(ctx, cfg, "account", logger)
}

// run is the internal implementation; accountDir is injected for tests.
func run(ctx context.Context, cfg *config.Config, accountDir string, logger *txlog.Logger) error {
	start := time.Now()

	// ── Phase 1: Validate multi config ───────────────────────────────────────
	if cfg.TxModes.Multi == nil {
		return fmt.Errorf("multirunner: txModes.multi is nil")
	}
	multi := cfg.TxModes.Multi

	// ── Phase 2: Load private keys ────────────────────────────────────────────
	keyPath := accountDir + "/privatekey"
	wallets, err := wallet.LoadPrivateKeysFromFile(keyPath, multi.KeyCount)
	if err != nil {
		return fmt.Errorf("multirunner: load private keys: %w", err)
	}

	// ── Phase 3: Dial sender RPC ──────────────────────────────────────────────
	rawClient, err := transport.NewHTTPClient(ctx, cfg.RPC.URL, cfg.Transport.SenderMaxIdleConnsPerHost, cfg.RPC.DialTimeoutMs)
	if err != nil {
		return fmt.Errorf("multirunner: dial rpc: %w", err)
	}
	client := ethclient.NewClient(rawClient)

	// ── Phase 4: Chain ID ─────────────────────────────────────────────────────
	chainID, err := client.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("multirunner: get chainID: %w", err)
	}

	// ── Phase 5: Probe 1559 ───────────────────────────────────────────────────
	txType, reason, err := sender.Probe1559(ctx, client)
	if err != nil {
		return fmt.Errorf("multirunner: probe 1559: %w", err)
	}
	_ = reason

	// ── Phase 6: Init nonce trackers ──────────────────────────────────────────
	eg, egCtx := errgroup.WithContext(ctx)
	for _, w := range wallets {
		w := w
		eg.Go(func() error {
			if err := w.NonceTracker().InitConfirmed(egCtx, client, w.Address()); err != nil {
				return fmt.Errorf("multirunner: init nonce for %s: %w", w.Address().Hex(), err)
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return err
	}

	// ── Phase 7: Build tx builders ────────────────────────────────────────────
	// One shared builder (stateless).
	builder, err := sender.NewBuilder(config.TxModeConfig{
		Kind:   multi.Kind,
		Params: multi.Params,
	})
	if err != nil {
		return fmt.Errorf("multirunner: build tx builder: %w", err)
	}

	// ── Phase 8: Build governors ──────────────────────────────────────────────
	governors := make([]rate.Governor, len(wallets))
	for i := range wallets {
		g, err := rate.New(rate.Config{
			Kind:       multi.RateMode.Kind,
			DurationMs: multi.RateMode.DurationMs,
			Count:      multi.RateMode.Count,
			TargetRps:  multi.RateMode.TargetRps,
			IntervalMs: multi.RateMode.IntervalMs,
		})
		if err != nil {
			return fmt.Errorf("multirunner: build governor[%d]: %w", i, err)
		}
		governors[i] = g
	}

	// ── Phase 9: Build metrics ────────────────────────────────────────────────
	labels := make([]string, len(wallets))
	for i, w := range wallets {
		labels[i] = shortAddress(w)
	}
	metrics := NewMultiMetrics(labels)

	// ── Phase 10: Start progress reporter ─────────────────────────────────────
	var totalPerWallet int64
	var timeMode bool
	switch multi.RateMode.Kind {
	case "count":
		totalPerWallet = int64(multi.RateMode.Count)
	case "duration":
		totalPerWallet = int64(multi.RateMode.DurationMs)
		timeMode = true
	case "hybrid":
		totalPerWallet = int64(multi.RateMode.DurationMs)
		timeMode = true
	case "targetRps", "interval":
		totalPerWallet = 0
	}

	runnerui.PrintHeader(os.Stderr, runnerui.HeaderInfo{
		Mode:             "multi",
		Endpoint:         cfg.RPC.URL,
		ChainID:          chainID,
		ProbeTxType:      txType,
		EffectiveTxType:  runnerui.EffectiveTxType(multi.Params, txType),
		WaitForReceipt:   multi.WaitForReceipt,
		ReceiptTimeoutMs: cfg.Transport.ReceiptTimeoutMs,
		ReceiptPollMs:    cfg.Transport.ReceiptPollMs,
		ModeSummary:      runnerui.RateModeSummary(multi.RateMode) + " per wallet",
		Wallets:          labels,
	})

	chainState := sender.NewChainState()
	eventSink := events.NewRing(50)
	latencyHist := latency.New(1000)

	reporter := teatui.New(teatui.Config{
		Mode:           teatui.ModeMulti,
		Labels:         labels,
		Total:          totalPerWallet,
		TimeMode:       timeMode,
		RefreshMs:      cfg.Transport.ProgressRefreshMs,
		WaitForReceipt: multi.WaitForReceipt,
		Writer:         os.Stderr,
		Multi:          metrics,
		Chain:          chainState,
		Events:         eventSink,
		Latency:        latencyHist,
	})

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	if err := reporter.Start(runCtx); err != nil {
		return fmt.Errorf("multirunner: start progress reporter: %w", err)
	}

	// ── Phase 11: Start sender loops ──────────────────────────────────────────
	skipHeadRefresh := builder.HasStaticFees()
	waitFuncs := make([]func(), len(wallets))
	for i, w := range wallets {
		w := w
		i := i
		wait, err := sender.Run(runCtx, client, sender.LoopConfig{
			ChainID:           chainID,
			TxType:            txType,
			SendTimeoutMs:     cfg.Transport.SendTimeoutMs,
			InflightPerWallet: 1,
			HeaderRefreshMs:   2000,
			SkipHeadRefresh:   skipHeadRefresh,
			WaitForReceipt:    multi.WaitForReceipt,
			ReceiptTimeoutMs:  cfg.Transport.ReceiptTimeoutMs,
			ReceiptPollMs:     cfg.Transport.ReceiptPollMs,
			ChainState:        chainState,
			EventSink:         eventSink,
			Latency:           latencyHist,
			TxLogger:             logger,
			StopOnReceiptTimeout: multi.WaitForReceipt,
		}, []*wallet.Wallet{w}, builder, governors[i], metrics.Shard(i))
		if err != nil {
			runCancel()
			return fmt.Errorf("multirunner: start sender loop[%d]: %w", i, err)
		}
		waitFuncs[i] = wait
	}

	// ── Phase 12: Watcher + wait for stop ─────────────────────────────────────
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				allStop := true
				for _, g := range governors {
					if !g.ShouldStop() {
						allStop = false
						break
					}
				}
				if allStop {
					runCancel()
					return
				}
			case <-runCtx.Done():
				return
			}
		}
	}()

	select {
	case <-runCtx.Done():
	case <-ctx.Done():
		runCancel()
	}

	// ── Phase 13: Drain ───────────────────────────────────────────────────────
	drainSecs := cfg.Runtime.GracefulDrainSeconds
	if drainSecs <= 0 {
		drainSecs = 5
	}
	drainCtx, drainCancel := context.WithTimeout(context.Background(), time.Duration(drainSecs)*time.Second)
	defer drainCancel()

	allDone := make(chan struct{})
	go func() {
		for _, wait := range waitFuncs {
			wait()
		}
		close(allDone)
	}()

	select {
	case <-allDone:
	case <-drainCtx.Done():
		log.Printf("multirunner: drain timeout after %ds", drainSecs)
	}

	reporter.Stop()
	reporter.Wait()

	// ── Phase 14: Print summary ───────────────────────────────────────────────
	exitReason := "completed"
	if ctx.Err() != nil {
		exitReason = "interrupted"
	} else if runCtx.Err() != nil {
		exitReason = "receipt-timeout"
	}
	runnerui.PrintSummary(os.Stderr, runnerui.SummaryInfo{
		Mode:       "multi",
		Wallets:    len(wallets),
		Snap:       metrics.Snapshot(),
		LatSnap:    latencyHist.Snapshot(),
		ChainState: chainState,
		Elapsed:    time.Since(start),
		Reason:     exitReason,
	})

	return nil
}

// shortAddress returns "0xABCD..1234" form for a wallet address.
func shortAddress(w *wallet.Wallet) string {
	hex := w.Address().Hex()
	if len(hex) < 10 {
		return hex
	}
	return hex[:6] + ".." + hex[len(hex)-4:]
}
