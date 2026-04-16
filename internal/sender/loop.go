package sender

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/danal/evm-hive/internal/events"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/rate"
	"github.com/danal/evm-hive/internal/txlog"
	"github.com/danal/evm-hive/internal/wallet"
)

// SenderMetrics is the subset of runner.Metrics used by the sender loop.
// Defining it here breaks the import cycle between sender and runner.
type SenderMetrics interface {
	RecordSent()
	RecordOk()
	RecordFail()
}

// SendClient is the subset of ethclient needed by the sender loop.
type SendClient interface {
	SendTransaction(ctx context.Context, tx *types.Transaction) error
	HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error)
	SuggestGasPrice(ctx context.Context) (*big.Int, error)
	SuggestGasTipCap(ctx context.Context) (*big.Int, error)
	TransactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error)
}

// LoopConfig holds configuration for the sender loop.
type LoopConfig struct {
	ChainID           *big.Int
	TxType            string             // TxTypeEIP1559 or TxTypeLegacy
	SendTimeoutMs     int                // >= 1; wraps each SendTransaction
	InflightPerWallet int                // >= 1; per-wallet in-flight semaphore capacity
	HeaderRefreshMs   int                // default 2000; how often we re-fetch head/gas hints
	SkipHeadRefresh   bool               // when true, disables head/fee refresher goroutine entirely
	WaitForReceipt    bool               // default false; when true, wait for receipt before recording ok/fail
	ReceiptTimeoutMs  int                // default 30000; only consulted when WaitForReceipt=true
	ReceiptPollMs     int                // default 500;   only consulted when WaitForReceipt=true
	ChainState        *ChainState        // optional; when set, head+gas hints are published here for external readers
	EventSink            *events.Ring       // optional; when set, sender pushes warn/err events
	Latency              *latency.Histogram // optional; when set, per-tx latency is recorded
	TxLogger             *txlog.Logger      // optional; when set, every tx is logged to NDJSON file
	StopOnReceiptTimeout bool               // when true, receipt timeout cancels all wallet goroutines
}

// Run spawns one goroutine per wallet. Each goroutine loops:
//
//	gov.Acquire(ctx) -> build tx -> sign -> sem.Acquire -> ctx.WithTimeout(SendTimeoutMs) -> client.SendTransaction -> release
//
// Exits on ctx cancel OR gov ErrStopped. Returns a wait func that blocks until every goroutine has exited.
func Run(
	ctx context.Context,
	client SendClient,
	cfg LoopConfig,
	pool []*wallet.Wallet,
	builder Builder,
	gov rate.Governor,
	metrics SenderMetrics,
) (wait func(), err error) {
	// Validate config.
	if cfg.ChainID == nil {
		return nil, fmt.Errorf("sender: LoopConfig.ChainID must not be nil")
	}
	if cfg.TxType != TxTypeEIP1559 && cfg.TxType != TxTypeLegacy {
		return nil, fmt.Errorf("sender: LoopConfig.TxType must be %q or %q, got %q", TxTypeEIP1559, TxTypeLegacy, cfg.TxType)
	}
	if cfg.SendTimeoutMs < 1 {
		return nil, fmt.Errorf("sender: LoopConfig.SendTimeoutMs must be >= 1, got %d", cfg.SendTimeoutMs)
	}
	if cfg.InflightPerWallet < 1 {
		return nil, fmt.Errorf("sender: LoopConfig.InflightPerWallet must be >= 1, got %d", cfg.InflightPerWallet)
	}
	if cfg.HeaderRefreshMs <= 0 {
		cfg.HeaderRefreshMs = 2000
	}
	if cfg.WaitForReceipt {
		if cfg.ReceiptTimeoutMs <= 0 {
			cfg.ReceiptTimeoutMs = 30000
		}
		if cfg.ReceiptPollMs <= 0 {
			cfg.ReceiptPollMs = 500
		}
		if cfg.ReceiptPollMs > cfg.ReceiptTimeoutMs {
			return nil, fmt.Errorf("sender: LoopConfig.ReceiptPollMs (%d) must be <= ReceiptTimeoutMs (%d)", cfg.ReceiptPollMs, cfg.ReceiptTimeoutMs)
		}
	}

	// Publish head and gas hints to caller's ChainState when provided; otherwise
	// use a private one so the internal code path is identical.
	chainState := cfg.ChainState
	if chainState == nil {
		chainState = NewChainState()
	}

	// doFetch performs one round of head + gas hint fetching.
	doFetch := func() {
		h, err := client.HeaderByNumber(ctx, nil)
		if err != nil {
			log.Printf("sender: head refresher: HeaderByNumber: %v", err)
		} else {
			chainState.head.Store(h)
		}

		// Fetch both hints unconditionally so per-tx params.txType overrides
		// (eip1559 ↔ legacy) always have the right fee value available at
		// build time, regardless of the probe's result.
		tip, err := client.SuggestGasTipCap(ctx)
		if err != nil {
			log.Printf("sender: head refresher: SuggestGasTipCap: %v", err)
		} else {
			chainState.gasTipCap.Store(tip)
		}
		gp, err := client.SuggestGasPrice(ctx)
		if err != nil {
			log.Printf("sender: head refresher: SuggestGasPrice: %v", err)
		} else {
			chainState.gasPrice.Store(gp)
		}
		chainState.markFetched()
	}

	sendTimeout := time.Duration(cfg.SendTimeoutMs) * time.Millisecond
	refreshInterval := time.Duration(cfg.HeaderRefreshMs) * time.Millisecond

	// loopCtx is used by wallet goroutines. Cancelling it stops all of them.
	// StopOnReceiptTimeout triggers loopCancel on the first receipt timeout.
	loopCtx, loopCancel := context.WithCancel(ctx)

	// walletsCtx is cancelled when all wallet goroutines have exited,
	// which signals the head refresher to stop even if the parent ctx is still live.
	walletsCtx, walletsCancel := context.WithCancel(loopCtx)

	var walletWg sync.WaitGroup
	var wg sync.WaitGroup

	if !cfg.SkipHeadRefresh {
		// Eager first fetch before any wallet goroutine starts sending.
		doFetch()

		// Head refresher goroutine — exits on parent ctx OR once all wallets are done.
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(refreshInterval)
			defer ticker.Stop()
			for {
				select {
				case <-walletsCtx.Done():
					return
				case <-ticker.C:
					doFetch()
				}
			}
		}()
	}

	// Per-wallet goroutines.
	for _, w := range pool {
		w := w
		walletWg.Add(1)
		wg.Add(1)
		go func() {
			defer walletWg.Done()
			defer wg.Done()
			sem := make(chan struct{}, cfg.InflightPerWallet)
			src := shortAddr(w.Address())

			for {
				if err := gov.Acquire(loopCtx); err != nil {
					return
				}

				head := chainState.head.Load()
				tipCap := chainState.gasTipCap.Load()
				gasPrice := chainState.gasPrice.Load()

				bc := BuildContext{
					ChainID:   cfg.ChainID,
					TxType:    cfg.TxType,
					Head:      head,
					GasTipCap: tipCap,
					GasPrice:  gasPrice,
				}

				tx, buildErr := builder.Build(loopCtx, w, bc)
				if buildErr != nil {
					metrics.RecordFail()
					gov.Done(loopCtx)
					continue
				}

				signer := types.LatestSignerForChainID(cfg.ChainID)
				signed, signErr := types.SignTx(tx, signer, w.PrivateKey())
				if signErr != nil {
					metrics.RecordFail()
					gov.Done(loopCtx)
					continue
				}

				// Acquire in-flight semaphore slot.
				select {
				case sem <- struct{}{}:
				case <-loopCtx.Done():
					gov.Done(loopCtx)
					return
				}

				sendCtx, cancel := context.WithTimeout(loopCtx, sendTimeout)
				metrics.RecordSent()
				t0 := time.Now()
				sendErr := client.SendTransaction(sendCtx, signed)
				cancel()
				<-sem

				if loopCtx.Err() != nil {
					gov.Done(loopCtx)
					return
				}

				txHashHex := signed.Hash().Hex()
				txNonce := signed.Nonce()

				if sendErr != nil {
					if errors.Is(sendErr, context.DeadlineExceeded) {
						emitEvent(cfg.EventSink, events.SeverityWarn, src, "send timeout")
					} else {
						emitEvent(cfg.EventSink, events.SeverityErr, src, fmt.Sprintf("send failed: %v", sendErr))
					}
					if !sendErrIsReplay(sendErr) {
						w.NonceTracker().Rollback()
						emitEvent(cfg.EventSink, events.SeverityWarn, src, "nonce rollback")
					}
					recordTx(cfg.TxLogger, src, txHashHex, txNonce, "fail", 0, sendErr.Error())
					metrics.RecordFail()
					gov.Done(loopCtx)
					continue
				}

				if cfg.WaitForReceipt {
					receiptTimeout := time.Duration(cfg.ReceiptTimeoutMs) * time.Millisecond
					receiptPoll := time.Duration(cfg.ReceiptPollMs) * time.Millisecond
					receiptCtx, receiptCancel := context.WithTimeout(loopCtx, receiptTimeout)
					receipt, recErr := WaitForReceipt(receiptCtx, client, signed.Hash(), receiptPoll, receiptTimeout)
					receiptCancel()

					if loopCtx.Err() != nil {
						gov.Done(loopCtx)
						return
					}

					hashStr := shortHash(signed.Hash())
					lat := time.Since(t0)
					if recErr != nil {
						emitEvent(cfg.EventSink, events.SeverityWarn, src, fmt.Sprintf("receipt timeout tx=%s", hashStr))
						recordTx(cfg.TxLogger, src, txHashHex, txNonce, "timeout", lat, recErr.Error())
						metrics.RecordFail()
						if cfg.StopOnReceiptTimeout {
							emitEvent(cfg.EventSink, events.SeverityErr, src, "stopping: receipt timeout (StopOnReceiptTimeout)")
							loopCancel()
							gov.Done(loopCtx)
							return
						}
					} else if receipt.Status == 0 {
						emitEvent(cfg.EventSink, events.SeverityErr, src, fmt.Sprintf("receipt status=0 tx=%s", hashStr))
						recordTx(cfg.TxLogger, src, txHashHex, txNonce, "fail", lat, "receipt status=0")
						metrics.RecordFail()
					} else {
						recordLatency(cfg.Latency, lat)
						recordTx(cfg.TxLogger, src, txHashHex, txNonce, "ok", lat, "")
						metrics.RecordOk()
					}
				} else {
					lat := time.Since(t0)
					recordLatency(cfg.Latency, lat)
					recordTx(cfg.TxLogger, src, txHashHex, txNonce, "ok", lat, "")
					metrics.RecordOk()
				}

				gov.Done(loopCtx)
			}
		}()
	}

	// Cancel walletsCtx once all wallet goroutines exit, so the head refresher stops.
	go func() {
		walletWg.Wait()
		walletsCancel()
	}()

	wait = func() {
		wg.Wait()
		loopCancel()
	}
	return wait, nil
}

// recordTx writes one NDJSON line when TxLogger is set; no-op when nil.
func recordTx(l *txlog.Logger, wallet string, hash string, nonce uint64, status string, latency time.Duration, errMsg string) {
	if l == nil {
		return
	}
	_ = l.Record(txlog.TxRecord{
		Timestamp: time.Now(),
		Wallet:    wallet,
		TxHash:    hash,
		Status:    status,
		LatencyMs: latency.Milliseconds(),
		Nonce:     nonce,
		Error:     errMsg,
	})
}

// emitEvent pushes e when ring is non-nil; no-op otherwise.
func emitEvent(ring *events.Ring, sev events.Severity, src, msg string) {
	if ring == nil {
		return
	}
	ring.Push(events.Event{Timestamp: time.Now(), Severity: sev, Source: src, Message: msg})
}

// recordLatency is a nil-safe Record wrapper.
func recordLatency(h *latency.Histogram, d time.Duration) {
	if h == nil {
		return
	}
	h.Record(d)
}

func shortAddr(a common.Address) string {
	hex := a.Hex()
	if len(hex) < 10 {
		return hex
	}
	return hex[:6] + ".." + hex[len(hex)-4:]
}

func shortHash(h common.Hash) string {
	s := h.Hex()
	if len(s) < 10 {
		return s
	}
	return s[:6] + ".." + s[len(s)-4:]
}

// sendErrIsReplay reports whether the error suggests the tx (or a tx with this
// nonce) was already accepted by the node, meaning the local nonce should NOT
// be rolled back.
func sendErrIsReplay(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already known") ||
		strings.Contains(msg, "nonce too low") ||
		strings.Contains(msg, "replacement transaction underpriced")
}
