package sender

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/core/types"

	"github.com/danal/evm-hive/internal/rate"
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
}

// LoopConfig holds configuration for the sender loop.
type LoopConfig struct {
	ChainID           *big.Int
	TxType            string // TxTypeEIP1559 or TxTypeLegacy
	SendTimeoutMs     int    // >= 1; wraps each SendTransaction
	InflightPerWallet int    // >= 1; per-wallet in-flight semaphore capacity
	HeaderRefreshMs   int    // default 2000; how often we re-fetch head/gas hints
}

// atomicHead holds an atomically stored *types.Header.
type atomicHead struct {
	v atomic.Pointer[types.Header]
}

// atomicBigInt holds an atomically stored *big.Int.
type atomicBigInt struct {
	v atomic.Pointer[big.Int]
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

	// Shared atomic state for head and gas hints.
	var headPtr atomicHead
	var tipCapPtr atomicBigInt
	var gasPricePtr atomicBigInt

	// doFetch performs one round of head + gas hint fetching.
	doFetch := func() {
		h, err := client.HeaderByNumber(ctx, nil)
		if err != nil {
			log.Printf("sender: head refresher: HeaderByNumber: %v", err)
		} else {
			headPtr.v.Store(h)
		}

		if cfg.TxType == TxTypeEIP1559 {
			tip, err := client.SuggestGasTipCap(ctx)
			if err != nil {
				log.Printf("sender: head refresher: SuggestGasTipCap: %v", err)
			} else {
				tipCapPtr.v.Store(tip)
			}
		} else {
			gp, err := client.SuggestGasPrice(ctx)
			if err != nil {
				log.Printf("sender: head refresher: SuggestGasPrice: %v", err)
			} else {
				gasPricePtr.v.Store(gp)
			}
		}
	}

	// Eager first fetch before any wallet goroutine starts sending.
	doFetch()

	sendTimeout := time.Duration(cfg.SendTimeoutMs) * time.Millisecond
	refreshInterval := time.Duration(cfg.HeaderRefreshMs) * time.Millisecond

	// walletsCtx is cancelled when all wallet goroutines have exited,
	// which signals the head refresher to stop even if the parent ctx is still live.
	walletsCtx, walletsCancel := context.WithCancel(ctx)

	var walletWg sync.WaitGroup
	var wg sync.WaitGroup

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

	// Per-wallet goroutines.
	for _, w := range pool {
		w := w
		walletWg.Add(1)
		wg.Add(1)
		go func() {
			defer walletWg.Done()
			defer wg.Done()
			sem := make(chan struct{}, cfg.InflightPerWallet)

			for {
				if err := gov.Acquire(ctx); err != nil {
					// ErrStopped or ctx.Err() — both mean we should stop.
					return
				}

				head := headPtr.v.Load()
				tipCap := tipCapPtr.v.Load()
				gasPrice := gasPricePtr.v.Load()

				bc := BuildContext{
					ChainID:   cfg.ChainID,
					TxType:    cfg.TxType,
					Head:      head,
					GasTipCap: tipCap,
					GasPrice:  gasPrice,
				}

				tx, buildErr := builder.Build(ctx, w, bc)
				if buildErr != nil {
					metrics.RecordFail()
					gov.Done(ctx)
					continue
				}

				signer := types.LatestSignerForChainID(cfg.ChainID)
				signed, signErr := types.SignTx(tx, signer, w.PrivateKey())
				if signErr != nil {
					metrics.RecordFail()
					gov.Done(ctx)
					continue
				}

				// Acquire in-flight semaphore slot.
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					gov.Done(ctx)
					return
				}

				sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
				metrics.RecordSent()
				sendErr := client.SendTransaction(sendCtx, signed)
				cancel()
				<-sem

				// If the parent ctx was cancelled, exit immediately without
				// recording a metric — the send was aborted by shutdown, not a
				// real failure.
				if ctx.Err() != nil {
					gov.Done(ctx)
					return
				}

				if sendErr != nil {
					metrics.RecordFail()
				} else {
					metrics.RecordOk()
				}

				gov.Done(ctx)
			}
		}()
	}

	// Cancel walletsCtx once all wallet goroutines exit, so the head refresher stops.
	go func() {
		walletWg.Wait()
		walletsCancel()
	}()

	wait = func() { wg.Wait() }
	return wait, nil
}
