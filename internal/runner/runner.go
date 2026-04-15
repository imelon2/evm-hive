package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/funding"
	"github.com/danal/evm-hive/internal/rate"
	"github.com/danal/evm-hive/internal/readrpc"
	"github.com/danal/evm-hive/internal/sender"
	"github.com/danal/evm-hive/internal/transport"
	"github.com/danal/evm-hive/internal/tui"
	"github.com/danal/evm-hive/internal/wallet"
)

// ErrDrainTimeout is returned by Run when the graceful drain period expires
// before all sender and read goroutines have exited.
var ErrDrainTimeout = errors.New("runner: graceful drain timeout")

// WiringPhases returns the ordered list of phase names that Run executes.
// This is a test-only helper used to assert wiring order without running Run.
func WiringPhases() []string {
	return wiringPhases
}

// wiringPhases is the canonical ordered list of the 12 wiring steps.
var wiringPhases = []string{
	"dial sender client",
	"build dedicated read client",
	"chain ID",
	"probe 1559",
	"derive wallet pool",
	"load master key",
	"fund wallets",
	"init nonce trackers",
	"build resolver",
	"start metrics and TUI",
	"start read-rpc scheduler",
	"start senders",
}

// headProviderAdapter adapts *ethclient.Client to readrpc.HeadProvider.
type headProviderAdapter struct {
	client *ethclient.Client
}

func (h *headProviderAdapter) LatestBlockNumber(ctx context.Context) (uint64, error) {
	return h.client.BlockNumber(ctx)
}

// Run wires all subsystems and runs the stress tool until ctx is cancelled or
// the rate governor signals stop. It returns nil on clean shutdown.
func Run(ctx context.Context, cfg *config.Config) error {
	logger := log.Default()

	// ── Phase 1: Dial sender client ──────────────────────────────────────────
	logger.Println("dialing RPC")
	rawSenderRPC, err := transport.NewHTTPClient(ctx, cfg.RPC.URL, cfg.Transport.SenderMaxIdleConnsPerHost, cfg.RPC.DialTimeoutMs)
	if err != nil {
		return fmt.Errorf("runner: dial sender client: %w", err)
	}
	senderEthClient := ethclient.NewClient(rawSenderRPC)

	// ── Phase 2: Build dedicated read client ─────────────────────────────────
	rawRPCClient, err := readrpc.NewDedicatedClient(
		ctx,
		cfg.RPC.URL,
		cfg.Transport.ReadMaxIdleConnsPerHost,
		cfg.RPC.DialTimeoutMs,
	)
	if err != nil {
		return fmt.Errorf("runner: build dedicated read client: %w", err)
	}

	// ── Phase 3: Chain ID ─────────────────────────────────────────────────────
	chainID, err := senderEthClient.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("runner: get chainID: %w", err)
	}
	logger.Printf("chainID=%s", chainID.String())

	// ── Phase 4: Probe 1559 ───────────────────────────────────────────────────
	txType, reason, err := sender.Probe1559(ctx, senderEthClient)
	if err != nil {
		return fmt.Errorf("runner: 1559 probe: %w", err)
	}
	logger.Printf("txType=%s (reason=%s)", txType, reason)

	// ── Phase 5: Derive wallet pool ───────────────────────────────────────────
	logger.Printf("generating wallets (n=%d)", cfg.WalletPool.Size)
	pool, err := wallet.Generate(cfg.WalletPool.Seed, cfg.WalletPool.Size)
	if err != nil {
		return fmt.Errorf("runner: generate wallet pool: %w", err)
	}

	// ── Phase 6: Load master key ──────────────────────────────────────────────
	masterKeyHex, err := cfg.MasterKey()
	if err != nil {
		return fmt.Errorf("runner: load master key: %w", err)
	}
	masterKeyHex = strings.TrimPrefix(masterKeyHex, "0x")
	masterKey, err := crypto.HexToECDSA(masterKeyHex)
	if err != nil {
		return fmt.Errorf("runner: parse master key: %w", err)
	}

	// ── Phase 7: Fund wallets ─────────────────────────────────────────────────
	logger.Println("funding wallets")
	if err := funding.Fund(ctx, senderEthClient, cfg.Funding, masterKey, pool, txType); err != nil {
		return fmt.Errorf("runner: fund wallets: %w", err)
	}

	// ── Phase 8: Init nonce trackers ──────────────────────────────────────────
	logger.Println("funded; initializing nonce trackers")
	for _, w := range pool {
		if err := w.NonceTracker().Init(ctx, senderEthClient, w.Address()); err != nil {
			return fmt.Errorf("runner: init nonce tracker for %s: %w", w.Address().Hex(), err)
		}
	}

	// ── Phase 9: Build resolver ───────────────────────────────────────────────
	headProvider := &headProviderAdapter{client: senderEthClient}
	resolver := readrpc.NewResolver(cfg.WalletPool.Seed, headProvider, map[string]string{})

	// ── Phase 10: Start metrics and TUI ──────────────────────────────────────
	metrics := NewMetrics()
	header := tui.Header{
		ChainID:  chainID.String(),
		Endpoint: cfg.RPC.URL,
		TxType:   txType,
		TxKind:   cfg.TxMode.Kind,
		RateKind: cfg.RateMode.Kind,
		WalletN:  len(pool),
	}
	out := tui.New(header, metrics, cfg.TUI.RefreshMs)

	// Ensure TUI is torn down even on early return.
	tuiStarted := false
	defer func() {
		if tuiStarted {
			out.Stop()
			out.Wait()
		}
	}()

	if err := out.Start(ctx); err != nil {
		return fmt.Errorf("runner: start TUI: %w", err)
	}
	tuiStarted = true

	// ── Phase 11: Start read-rpc scheduler ───────────────────────────────────
	logger.Printf("starting read-rpc scheduler (n=%d)", len(cfg.ReadRpcTasks))
	readRpcCtx, readRpcCancel := context.WithCancel(ctx)
	defer readRpcCancel()

	sched := readrpc.NewScheduler(rawRPCClient, resolver, cfg.ReadRpcTasks, metrics)
	readWait := sched.Start(readRpcCtx)

	// ── Phase 12: Start senders ───────────────────────────────────────────────
	logger.Printf("starting senders (n=%d)", len(pool))

	gov, err := rate.New(rate.Config{
		Kind:       cfg.RateMode.Kind,
		DurationMs: cfg.RateMode.DurationMs,
		Count:      cfg.RateMode.Count,
		TargetRps:  cfg.RateMode.TargetRps,
	})
	if err != nil {
		return fmt.Errorf("runner: create rate governor: %w", err)
	}

	builder, err := sender.NewBuilder(cfg.TxMode)
	if err != nil {
		return fmt.Errorf("runner: create tx builder: %w", err)
	}

	// runCtx is cancelled when the governor says stop OR parent ctx cancels.
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	senderWait, err := sender.Run(runCtx, senderEthClient, sender.LoopConfig{
		ChainID:           chainID,
		TxType:            txType,
		SendTimeoutMs:     cfg.Transport.SendTimeoutMs,
		InflightPerWallet: cfg.Transport.InflightPerWallet,
	}, pool, builder, gov, metrics)
	if err != nil {
		return fmt.Errorf("runner: start senders: %w", err)
	}

	// Watcher goroutine: polls gov.ShouldStop() every 100ms and cancels runCtx.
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

	// Block until runCtx or parent ctx is done.
	select {
	case <-runCtx.Done():
	case <-ctx.Done():
	}

	logger.Println("graceful drain")

	// ── Drain phase ──────────────────────────────────────────────────────────
	drainDuration := time.Duration(cfg.Runtime.GracefulDrainSeconds) * time.Second
	drainCtx, drainCancel := context.WithTimeout(context.Background(), drainDuration)
	defer drainCancel()

	// Stop read-rpc scheduler first.
	readRpcCancel()

	// Wait for senders and reads with drain timeout.
	senderDone := make(chan struct{})
	go func() {
		senderWait()
		close(senderDone)
	}()

	readDone := make(chan struct{})
	go func() {
		readWait()
		close(readDone)
	}()

	drainTimedOut := false
	select {
	case <-senderDone:
	case <-drainCtx.Done():
		logger.Println("graceful drain timeout")
		drainTimedOut = true
	}

	select {
	case <-readDone:
	case <-drainCtx.Done():
	}

	// ── Stop TUI ──────────────────────────────────────────────────────────────
	tuiStarted = false // prevent defer from double-stopping
	out.Stop()
	out.Wait()

	// ── Final summary ─────────────────────────────────────────────────────────
	out.FinalSummary(metrics.Snapshot())

	logger.Println("done")
	if drainTimedOut {
		return ErrDrainTimeout
	}
	return nil
}
