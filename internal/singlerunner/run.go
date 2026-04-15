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
	"github.com/danal/evm-hive/internal/rate"
	"github.com/danal/evm-hive/internal/runnerui"
	"github.com/danal/evm-hive/internal/sender"
	"github.com/danal/evm-hive/internal/singletui"
	"github.com/danal/evm-hive/internal/transport"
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
func Run(ctx context.Context, cfg *config.Config) error {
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
	if err := w.NonceTracker().Init(ctx, client, w.Address()); err != nil {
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
		Mode:            "single",
		Endpoint:        cfg.RPC.URL,
		ChainID:         chainID,
		ProbeTxType:     txType,
		EffectiveTxType: runnerui.EffectiveTxType(single.Params, txType),
		WaitForReceipt:  single.WaitForReceipt,
		ModeSummary:     runnerui.RateModeSummary(single.RateMode),
		Wallets:         []string{singletui.ShortAddress(w.Address())},
	})

	// ── Phase 12: Start sender loop ───────────────────────────────────────────
	// Hard-cap inflightPerWallet=1: single-wallet nonce is serial.
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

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
	case "targetRps":
		total = 0
	}
	reporter := singletui.New(singletui.Config{
		Label:          singletui.ShortAddress(w.Address()),
		Total:          total,
		TimeMode:       timeMode,
		RefreshMs:      cfg.Transport.ProgressRefreshMs,
		WaitForReceipt: single.WaitForReceipt,
		Writer:         os.Stderr,
	}, metrics)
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
	elapsed := time.Since(start).Round(time.Millisecond)
	fmt.Fprintf(os.Stdout, "single: sent=%d ok=%d fail=%d elapsed=%s\n",
		metrics.Sent(), metrics.Ok(), metrics.Fail(), elapsed)

	return nil
}
