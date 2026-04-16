// Package singlerunner implements the single-wallet tx loop for evm-hive single.
package singlerunner

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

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
	"validate single config",
	"resolve master key",
	"dial sender RPC",
	"chain ID",
	"probe 1559",
	"build single wallet",
	"init nonce tracker",
	"build tx builder",
	"build governor",
	"determine skipHeadRefresh",
	"build metrics",
	"start sender loop",
	"start progress reporter",
	"start watcher goroutine",
	"wait for stop",
	"drain senders",
	"print summary",
}

// Run executes the single-wallet tx loop described by cfg.TxModes.Single.
// It prints a final summary line to stdout on completion.
// logger may be nil; when non-nil every tx is recorded to the log file.
func Run(ctx context.Context, cfg *config.Config, logger *txlog.Logger) error {
	start := time.Now()

	// ── Phase 1: Validate single config ──────────────────────────────────────
	if cfg.TxModes.Single == nil {
		return fmt.Errorf("singlerunner: txModes.single is nil")
	}
	single := cfg.TxModes.Single

	// ── Phase 2: Resolve master key ───────────────────────────────────────────
	keyHex, err := cfg.SingleMasterKey()
	if err != nil {
		return fmt.Errorf("singlerunner: resolve master key: %w", err)
	}
	masterKey, err := crypto.HexToECDSA(keyHex)
	if err != nil {
		return fmt.Errorf("singlerunner: parse master key: %w", err)
	}

	// ── Phase 3: Dial sender RPC ──────────────────────────────────────────────
	rawClient, err := transport.NewHTTPClient(ctx, cfg.RPC.URL, cfg.Transport.SenderMaxIdleConnsPerHost, cfg.RPC.DialTimeoutMs)
	if err != nil {
		return fmt.Errorf("singlerunner: dial rpc: %w", err)
	}
	client := ethclient.NewClient(rawClient)

	// ── Phase 4: Chain ID ─────────────────────────────────────────────────────
	chainID, err := client.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("singlerunner: get chainID: %w", err)
	}

	// ── Phase 5: Probe 1559 ───────────────────────────────────────────────────
	txType, reason, err := sender.Probe1559(ctx, client)
	if err != nil {
		return fmt.Errorf("singlerunner: probe 1559: %w", err)
	}
	_ = reason // reason folded into the header below

	// ── Phase 6: Build single wallet ──────────────────────────────────────────
	w := wallet.NewFromPrivateKey(masterKey)

	// ── Phase 7: Init nonce tracker ───────────────────────────────────────────
	if err := w.NonceTracker().InitConfirmed(ctx, client, w.Address()); err != nil {
		return fmt.Errorf("singlerunner: init nonce tracker: %w", err)
	}

	// ── Phase 8: Build tx builder ─────────────────────────────────────────────
	builder, err := sender.NewBuilder(config.TxModeConfig{
		Kind:   single.Kind,
		Params: single.Params,
	})
	if err != nil {
		return fmt.Errorf("singlerunner: build tx builder: %w", err)
	}

	// ── Phase 9: Build governor ───────────────────────────────────────────────
	gov, err := rate.New(rate.Config{
		Kind:       single.RateMode.Kind,
		DurationMs: single.RateMode.DurationMs,
		Count:      single.RateMode.Count,
		TargetRps:  single.RateMode.TargetRps,
		IntervalMs: single.RateMode.IntervalMs,
	})
	if err != nil {
		return fmt.Errorf("singlerunner: build governor: %w", err)
	}

	// ── Phase 10: Determine skipHeadRefresh ───────────────────────────────────
	skipHeadRefresh := builder.HasStaticFees()

	// ── Phase 11: Build metrics ───────────────────────────────────────────────
	metrics := newSingleMetrics()

	// Clean header block (stderr so stdout stays clean for the final summary).
	runnerui.PrintHeader(os.Stderr, runnerui.HeaderInfo{
		Mode:             "single",
		Endpoint:         cfg.RPC.URL,
		ChainID:          chainID,
		ProbeTxType:      txType,
		EffectiveTxType:  runnerui.EffectiveTxType(single.Params, txType),
		WaitForReceipt:   single.WaitForReceipt,
		ReceiptTimeoutMs: cfg.Transport.ReceiptTimeoutMs,
		ReceiptPollMs:    cfg.Transport.ReceiptPollMs,
		ModeSummary:      runnerui.RateModeSummary(single.RateMode),
		Wallets:          []string{teatui.ShortAddress(w.Address())},
	})

	// ── Phase 12: Start sender loop ───────────────────────────────────────────
	// Hard-cap inflightPerWallet=1: single-wallet nonce is serial.
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	chainState := sender.NewChainState()
	eventSink := events.NewRing(50)
	latencyHist := latency.New(1000)

	senderWait, err := sender.Run(runCtx, client, sender.LoopConfig{
		ChainID:           chainID,
		TxType:            txType,
		SendTimeoutMs:     cfg.Transport.SendTimeoutMs,
		InflightPerWallet: 1,
		HeaderRefreshMs:   2000,
		SkipHeadRefresh:   skipHeadRefresh,
		WaitForReceipt:    cfg.TxModes.Single.WaitForReceipt,
		ReceiptTimeoutMs:  cfg.Transport.ReceiptTimeoutMs,
		ReceiptPollMs:     cfg.Transport.ReceiptPollMs,
		ChainState:        chainState,
		EventSink:         eventSink,
		Latency:           latencyHist,
		TxLogger:             logger,
		StopOnReceiptTimeout: single.WaitForReceipt,
	}, []*wallet.Wallet{w}, builder, gov, metrics)
	if err != nil {
		return fmt.Errorf("singlerunner: start sender loop: %w", err)
	}

	// ── Phase 13: Start progress reporter ────────────────────────────────────
	var total int64
	var timeMode bool
	switch single.RateMode.Kind {
	case "count":
		total = int64(single.RateMode.Count)
	case "duration":
		total = int64(single.RateMode.DurationMs)
		timeMode = true
	case "hybrid":
		total = int64(single.RateMode.DurationMs)
		timeMode = true
	case "targetRps", "interval":
		total = 0
	}
	reporter := teatui.New(teatui.Config{
		Mode:           teatui.ModeSingle,
		Label:          teatui.ShortAddress(w.Address()),
		Total:          total,
		TimeMode:       timeMode,
		RefreshMs:      cfg.Transport.ProgressRefreshMs,
		WaitForReceipt: single.WaitForReceipt,
		Writer:         os.Stderr,
		Single:         metrics,
		Chain:          chainState,
		Events:         eventSink,
		Latency:        latencyHist,
	})
	if err := reporter.Start(runCtx); err != nil {
		return fmt.Errorf("singlerunner: start progress reporter: %w", err)
	}

	// ── Phase 14: Start watcher goroutine ─────────────────────────────────────
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if gov.ShouldStop() {
					runCancel()
					return
				}
			case <-runCtx.Done():
				return
			}
		}
	}()

	// ── Phase 15: Wait for stop ───────────────────────────────────────────────
	select {
	case <-runCtx.Done():
	case <-ctx.Done():
		runCancel()
	}

	// ── Phase 16: Drain senders ───────────────────────────────────────────────
	drainSecs := cfg.Runtime.GracefulDrainSeconds
	if drainSecs <= 0 {
		drainSecs = 5
	}
	drainCtx, drainCancel := context.WithTimeout(context.Background(), time.Duration(drainSecs)*time.Second)
	defer drainCancel()

	senderDone := make(chan struct{})
	go func() {
		senderWait()
		close(senderDone)
	}()

	select {
	case <-senderDone:
	case <-drainCtx.Done():
		log.Printf("singlerunner: drain timeout after %ds", drainSecs)
	}

	reporter.Stop()
	reporter.Wait()

	// ── Phase 17: Print summary ───────────────────────────────────────────────
	exitReason := "completed"
	if ctx.Err() != nil {
		exitReason = "interrupted"
	} else if runCtx.Err() != nil {
		exitReason = "receipt-timeout"
	}
	runnerui.PrintSummary(os.Stderr, runnerui.SummaryInfo{
		Mode:       "single",
		Snap:       metrics.Snapshot(),
		LatSnap:    latencyHist.Snapshot(),
		ChainState: chainState,
		Elapsed:    time.Since(start),
		Reason:     exitReason,
	})

	return nil
}
