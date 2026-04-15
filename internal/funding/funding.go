// Package funding transfers native ETH from a master key to a pool of wallets,
// using direct transfers for small pools and Multicall3 aggregate3Value for
// larger ones.
package funding

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/multicall3"
	"github.com/danal/evm-hive/internal/wallet"
)

// multicallBaseGas is the measured fixed overhead for aggregate3Value calls,
// used as a baseline when computing per-batch gas limits.
const multicallBaseGas = uint64(40_000)

const transferGasFallback = uint64(500_000)

const receiptPollInterval = 500 * time.Millisecond
const receiptTimeout = 30 * time.Second

// waitForReceipt polls for a transaction receipt until it is available, the
// context is cancelled, or the timeout elapses. It treats ethereum.NotFound
// and "not found" errors as "keep polling".
func waitForReceipt(ctx context.Context, client RPCClient, hash common.Hash, pollInterval, timeout time.Duration) (*types.Receipt, error) {
	deadline := time.Now().Add(timeout)
	for {
		receipt, err := client.TransactionReceipt(ctx, hash)
		if err == nil {
			return receipt, nil
		}
		if isNotFound(err) {
			// tx not yet mined — wait and retry
		} else {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("funding: receipt poll timeout for tx %s", hash.Hex())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// isNotFound reports whether err indicates a missing transaction (not yet mined).
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found")
}

// RPCClient is the subset of ethclient we need.
type RPCClient interface {
	ChainID(ctx context.Context) (*big.Int, error)
	PendingNonceAt(ctx context.Context, account common.Address) (uint64, error)
	SuggestGasPrice(ctx context.Context) (*big.Int, error)
	SuggestGasTipCap(ctx context.Context) (*big.Int, error)
	EstimateGas(ctx context.Context, call ethereum.CallMsg) (uint64, error)
	BalanceAt(ctx context.Context, account common.Address, blockNumber *big.Int) (*big.Int, error)
	SendTransaction(ctx context.Context, tx *types.Transaction) error
	TransactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error)
	HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error)
}

// Fund transfers NativeValue from masterKey to each pool wallet.
// Uses direct transfers when len(pool) <= threshold (default 10),
// otherwise Multicall3 chunks with batchSize = min(MulticallBatchCap, gasFit).
func Fund(ctx context.Context, client RPCClient, cfg config.FundingConfig, masterKey *ecdsa.PrivateKey, pool []*wallet.Wallet, txType string) error {
	// 1. Parse NativeValue.
	nativeValue := new(big.Int)
	if _, ok := nativeValue.SetString(cfg.NativeValue, 10); !ok {
		return fmt.Errorf("funding: invalid NativeValue %q", cfg.NativeValue)
	}
	if nativeValue.Sign() <= 0 {
		return fmt.Errorf("funding: NativeValue must be > 0, got %s", cfg.NativeValue)
	}

	// 2. chainID.
	chainID, err := client.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("funding: get chainID: %w", err)
	}

	masterAddr := crypto.PubkeyToAddress(masterKey.PublicKey)
	multicallAddr := common.HexToAddress(cfg.MulticallAddress)
	if cfg.MulticallAddress == "" {
		multicallAddr = multicall3.Address
	}

	const defaultThreshold = 10
	if len(pool) <= defaultThreshold {
		return directTransfers(ctx, client, cfg, chainID, masterAddr, masterKey, pool, nativeValue, txType)
	}
	return multicallTransfers(ctx, client, cfg, chainID, masterAddr, masterKey, pool, nativeValue, txType, multicallAddr)
}

// FundSponsor funds each wallet in pool with cfg.NativeValue wei from masterKey
// using Multicall3 aggregate3Value. Batches at a hard cap of 250 per tx. Never
// uses direct transfers. Performs a master-balance pre-check before batch 1 and
// fails loudly on partial-batch failure (no idempotency).
func FundSponsor(ctx context.Context, client RPCClient, cfg config.FundingConfig, masterKey *ecdsa.PrivateKey, pool []*wallet.Wallet, txType string) error {
	if len(pool) == 0 {
		return fmt.Errorf("sponsor: pool must not be empty")
	}

	// 1. Parse NativeValue.
	nativeValue := new(big.Int)
	if _, ok := nativeValue.SetString(cfg.NativeValue, 10); !ok {
		return fmt.Errorf("sponsor: invalid NativeValue %q", cfg.NativeValue)
	}
	if nativeValue.Sign() <= 0 {
		return fmt.Errorf("sponsor: NativeValue must be > 0, got %s", cfg.NativeValue)
	}

	// 2. Resolve addresses and chainID.
	chainID, err := client.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("sponsor: get chainID: %w", err)
	}
	masterAddr := crypto.PubkeyToAddress(masterKey.PublicKey)
	multicallAddr := multicall3.Address
	if cfg.MulticallAddress != "" {
		multicallAddr = common.HexToAddress(cfg.MulticallAddress)
	}

	// 3. Pre-check master balance.
	totalValue := new(big.Int).Mul(nativeValue, big.NewInt(int64(len(pool))))
	batchCount := int64((len(pool) + 249) / 250)
	gasPrice, err := client.SuggestGasPrice(ctx)
	if err != nil {
		return fmt.Errorf("sponsor: SuggestGasPrice: %w", err)
	}
	gasBudget := new(big.Int).Mul(
		new(big.Int).Mul(big.NewInt(batchCount), big.NewInt(int64(cfg.MaxGasPerBatch))),
		gasPrice,
	)
	required := new(big.Int).Add(totalValue, gasBudget)
	balance, err := client.BalanceAt(ctx, masterAddr, nil)
	if err != nil {
		return fmt.Errorf("sponsor: BalanceAt master: %w", err)
	}
	if balance.Cmp(required) < 0 {
		return fmt.Errorf("sponsor: insufficient master balance: have %s wei, need ~%s wei (%d wallets × %s + gas budget)",
			balance.String(), required.String(), len(pool), nativeValue.String())
	}
	log.Printf("sponsor: master balance check OK (balance=%s, required=%s)", balance.String(), required.String())

	// 4. Batch at hard cap 250.
	chunks := chunkWallets(pool, 250)
	signer := types.LatestSignerForChainID(chainID)

	for batchIdx, chunk := range chunks {
		startIdx := batchIdx * 250
		endIdx := startIdx + len(chunk) - 1

		// 5a. Re-fetch nonce per batch.
		nonce, err := client.PendingNonceAt(ctx, masterAddr)
		if err != nil {
			return sponsorBatchError(batchIdx, startIdx, endIdx, err, "get nonce")
		}

		// 5b. Build Call3Value entries.
		calls := make([]multicall3.Call3Value, len(chunk))
		for i, w := range chunk {
			calls[i] = multicall3.Call3Value{
				Target:       w.Address(),
				AllowFailure: false,
				Value:        new(big.Int).Set(nativeValue),
				CallData:     nil,
			}
		}

		// 5c. Encode calldata.
		calldata, err := multicall3.EncodeAggregate3Value(calls)
		if err != nil {
			return sponsorBatchError(batchIdx, startIdx, endIdx, err, "encode calldata")
		}

		// 5d. Batch value.
		batchValue := new(big.Int).Mul(nativeValue, big.NewInt(int64(len(chunk))))

		// 5e. EstimateGas with conservative fallback.
		gasLimit, err := client.EstimateGas(ctx, ethereum.CallMsg{
			From:  masterAddr,
			To:    &multicallAddr,
			Value: batchValue,
			Data:  calldata,
		})
		if err != nil {
			fallback := multicallSponsorFallbackGas(len(chunk), cfg.MaxGasPerBatch)
			log.Printf("sponsor: estimateGas batch %d fallback to %d: %v", batchIdx, fallback, err)
			gasLimit = fallback
		}

		// 5f. Build tx.
		tx, err := buildTx(ctx, client, cfg, chainID, masterAddr, &multicallAddr, batchValue, calldata, gasLimit, nonce, txType)
		if err != nil {
			return sponsorBatchError(batchIdx, startIdx, endIdx, err, "build tx")
		}

		// 5g. Sign.
		signed, err := types.SignTx(tx, signer, masterKey)
		if err != nil {
			return sponsorBatchError(batchIdx, startIdx, endIdx, err, "sign tx")
		}

		// 5h. Send and wait for receipt.
		if err := client.SendTransaction(ctx, signed); err != nil {
			return sponsorPartialError(batchIdx, startIdx, endIdx, err)
		}
		receipt, err := waitForReceipt(ctx, client, signed.Hash(), receiptPollInterval, receiptTimeout)
		if err != nil {
			return sponsorPartialError(batchIdx, startIdx, endIdx, err)
		}
		if receipt.Status != 1 {
			return sponsorPartialError(batchIdx, startIdx, endIdx,
				fmt.Errorf("tx reverted (status=%d)", receipt.Status))
		}
	}

	return verifyBalances(ctx, client, pool, nativeValue)
}

// multicallSponsorFallbackGas returns a conservative gas estimate for a batch
// of size n, clamped to maxGasPerBatch.
func multicallSponsorFallbackGas(n int, maxGasPerBatch uint64) uint64 {
	estimate := uint64(n)*80_000 + 40_000
	if estimate > maxGasPerBatch {
		return maxGasPerBatch
	}
	return estimate
}

// sponsorBatchError wraps an error with batch context but without the
// double-fund warning (used for pre-send failures).
func sponsorBatchError(batchIdx, startIdx, endIdx int, err error, op string) error {
	return fmt.Errorf("sponsor: batch %d (wallets [%d..%d]) %s failed: %w",
		batchIdx, startIdx, endIdx, op, err)
}

// sponsorPartialError wraps a send/receipt failure with the Q3 loud partial
// failure message. If batchIdx == 0, no double-fund warning is appended.
func sponsorPartialError(batchIdx, startIdx, endIdx int, err error) error {
	if batchIdx == 0 {
		return fmt.Errorf("sponsor: batch %d (wallets [%d..%d]) failed: %w",
			batchIdx, startIdx, endIdx, err)
	}
	prevEnd := startIdx - 1
	return fmt.Errorf("sponsor: batch %d (wallets [%d..%d]) failed: %w; WARNING: batches 0..%d already succeeded — re-running will double-fund wallets [0..%d]",
		batchIdx, startIdx, endIdx, err, batchIdx-1, prevEnd)
}

// directTransfers sends one tx per wallet serially.
func directTransfers(
	ctx context.Context,
	client RPCClient,
	cfg config.FundingConfig,
	chainID *big.Int,
	masterAddr common.Address,
	masterKey *ecdsa.PrivateKey,
	pool []*wallet.Wallet,
	nativeValue *big.Int,
	txType string,
) error {
	signer := types.LatestSignerForChainID(chainID)

	for i, w := range pool {
		// Re-fetch nonce from the node before each tx to stay robust against
		// drift from prior runs or interleaved sends by other processes.
		nonce, err := client.PendingNonceAt(ctx, masterAddr)
		if err != nil {
			return fmt.Errorf("funding: get nonce for wallet %d: %w", i, err)
		}

		to := w.Address()
		gasLimit, err := client.EstimateGas(ctx, ethereum.CallMsg{
			From:  masterAddr,
			To:    &to,
			Value: nativeValue,
		})
		if err != nil {
			log.Printf("funding: estimateGas for wallet %d fallback to %d: %v", i, transferGasFallback, err)
			gasLimit = transferGasFallback
		}

		tx, err := buildTx(ctx, client, cfg, chainID, masterAddr, &to, nativeValue, nil, gasLimit, nonce, txType)
		if err != nil {
			return fmt.Errorf("funding: build tx for wallet %d: %w", i, err)
		}

		signed, err := types.SignTx(tx, signer, masterKey)
		if err != nil {
			return fmt.Errorf("funding: sign tx for wallet %d: %w", i, err)
		}

		if err := client.SendTransaction(ctx, signed); err != nil {
			return fmt.Errorf("funding: send tx for wallet %d (nonce %d): %w", i, nonce, err)
		}

		receipt, err := waitForReceipt(ctx, client, signed.Hash(), receiptPollInterval, receiptTimeout)
		if err != nil {
			return fmt.Errorf("funding: receipt for wallet %d: %w", i, err)
		}
		if receipt.Status != 1 {
			return fmt.Errorf("funding: tx for wallet %d failed (status=%d)", i, receipt.Status)
		}
	}

	return verifyBalances(ctx, client, pool, nativeValue)
}

// multicallTransfers batches wallets into Multicall3 aggregate3Value calls.
func multicallTransfers(
	ctx context.Context,
	client RPCClient,
	cfg config.FundingConfig,
	chainID *big.Int,
	masterAddr common.Address,
	masterKey *ecdsa.PrivateKey,
	pool []*wallet.Wallet,
	nativeValue *big.Int,
	txType string,
	multicallAddr common.Address,
) error {
	// Compute gasFit via a 10-call trial.
	fit := computeGasFit(ctx, client, masterAddr, multicallAddr, nativeValue, cfg.MaxGasPerBatch)

	batchSize := min64(config.MulticallBatchCap, fit.BatchCountCap)
	if batchSize < 1 {
		batchSize = 1
	}

	nonce, err := client.PendingNonceAt(ctx, masterAddr)
	if err != nil {
		return fmt.Errorf("funding: get nonce: %w", err)
	}

	signer := types.LatestSignerForChainID(chainID)

	chunks := chunkWallets(pool, int(batchSize))
	for batchIdx, chunk := range chunks {
		calls := make([]multicall3.Call3Value, len(chunk))
		for i, w := range chunk {
			calls[i] = multicall3.Call3Value{
				Target:       w.Address(),
				AllowFailure: false,
				Value:        new(big.Int).Set(nativeValue),
				CallData:     nil,
			}
		}

		calldata, err := multicall3.EncodeAggregate3Value(calls)
		if err != nil {
			return fmt.Errorf("funding: encode batch %d: %w", batchIdx, err)
		}

		batchValue := new(big.Int).Mul(nativeValue, big.NewInt(int64(len(chunk))))

		// Estimate gas for this batch; fallback = chunkSize*perCallGas + multicallBaseGas.
		gasLimit, err := client.EstimateGas(ctx, ethereum.CallMsg{
			From:  masterAddr,
			To:    &multicallAddr,
			Value: batchValue,
			Data:  calldata,
		})
		if err != nil {
			fallback := uint64(len(chunk))*fit.PerCallGas + multicallBaseGas
			log.Printf("funding: estimateGas for batch %d fallback to %d: %v", batchIdx, fallback, err)
			gasLimit = fallback
		}

		tx, err := buildTx(ctx, client, cfg, chainID, masterAddr, &multicallAddr, batchValue, calldata, gasLimit, nonce, txType)
		if err != nil {
			return fmt.Errorf("funding: build batch tx %d: %w", batchIdx, err)
		}

		signed, err := types.SignTx(tx, signer, masterKey)
		if err != nil {
			return fmt.Errorf("funding: sign batch tx %d: %w", batchIdx, err)
		}

		if err := client.SendTransaction(ctx, signed); err != nil {
			return fmt.Errorf("funding: send batch tx %d: %w", batchIdx, err)
		}

		receipt, err := waitForReceipt(ctx, client, signed.Hash(), receiptPollInterval, receiptTimeout)
		if err != nil {
			return fmt.Errorf("funding: receipt for batch %d: %w", batchIdx, err)
		}
		if receipt.Status != 1 {
			return fmt.Errorf("funding: batch %d failed (status=%d)", batchIdx, receipt.Status)
		}

		nonce++
	}

	return verifyBalances(ctx, client, pool, nativeValue)
}

// gasFit holds the results of a gas estimation trial.
type gasFit struct {
	// PerCallGas is the measured gas cost per single Multicall3 call.
	PerCallGas uint64
	// BatchCountCap is the maximum number of calls that fit within maxGasPerBatch.
	BatchCountCap uint64
}

// computeGasFit estimates the per-call gas using a 10-call trial and returns
// both the per-call gas and the maximum batch count that fits within maxGasPerBatch.
func computeGasFit(
	ctx context.Context,
	client RPCClient,
	masterAddr common.Address,
	multicallAddr common.Address,
	nativeValue *big.Int,
	maxGasPerBatch uint64,
) gasFit {
	const trialSize = 10
	trialCalls := make([]multicall3.Call3Value, trialSize)
	dummy := common.HexToAddress("0x000000000000000000000000000000000000dead")
	for i := range trialCalls {
		trialCalls[i] = multicall3.Call3Value{
			Target:       dummy,
			AllowFailure: false,
			Value:        new(big.Int).Set(nativeValue),
			CallData:     nil,
		}
	}

	fallbackFit := gasFit{PerCallGas: 21_000, BatchCountCap: config.MulticallBatchCap}

	calldata, err := multicall3.EncodeAggregate3Value(trialCalls)
	if err != nil {
		return fallbackFit
	}

	trialValue := new(big.Int).Mul(nativeValue, big.NewInt(trialSize))
	estimatedGas, err := client.EstimateGas(ctx, ethereum.CallMsg{
		From:  masterAddr,
		To:    &multicallAddr,
		Value: trialValue,
		Data:  calldata,
	})
	if err != nil {
		return fallbackFit
	}

	perCallGas := estimatedGas / trialSize
	if perCallGas == 0 {
		return fallbackFit
	}

	if maxGasPerBatch <= multicallBaseGas {
		return gasFit{PerCallGas: perCallGas, BatchCountCap: 1}
	}
	batchCountCap := (maxGasPerBatch - multicallBaseGas) / perCallGas
	if batchCountCap < 1 {
		batchCountCap = 1
	}
	if batchCountCap > config.MulticallBatchCap {
		batchCountCap = config.MulticallBatchCap
	}
	return gasFit{PerCallGas: perCallGas, BatchCountCap: batchCountCap}
}

// buildTx constructs an unsigned transaction of the appropriate type.
func buildTx(
	ctx context.Context,
	client RPCClient,
	cfg config.FundingConfig,
	chainID *big.Int,
	from common.Address,
	to *common.Address,
	value *big.Int,
	data []byte,
	gasLimit uint64,
	nonce uint64,
	txType string,
) (*types.Transaction, error) {
	if txType == "eip1559" {
		tip, err := client.SuggestGasTipCap(ctx)
		if err != nil {
			return nil, fmt.Errorf("funding: SuggestGasTipCap: %w", err)
		}
		header, err := client.HeaderByNumber(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("funding: HeaderByNumber: %w", err)
		}
		baseFee := header.BaseFee
		if baseFee == nil {
			baseFee = new(big.Int)
		}
		// GasFeeCap = 2 * baseFee + tip
		gasFeeCap := new(big.Int).Add(new(big.Int).Mul(big.NewInt(2), baseFee), tip)

		return types.NewTx(&types.DynamicFeeTx{
			ChainID:   chainID,
			Nonce:     nonce,
			To:        to,
			Value:     value,
			Gas:       gasLimit,
			GasTipCap: tip,
			GasFeeCap: gasFeeCap,
			Data:      data,
		}), nil
	}

	// Legacy tx.
	gasPrice, err := client.SuggestGasPrice(ctx)
	if err != nil {
		return nil, fmt.Errorf("funding: SuggestGasPrice: %w", err)
	}
	return types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		To:       to,
		Value:    value,
		Gas:      gasLimit,
		GasPrice: gasPrice,
		Data:     data,
	}), nil
}

// verifyBalances checks that every wallet has at least nativeValue.
func verifyBalances(ctx context.Context, client RPCClient, pool []*wallet.Wallet, nativeValue *big.Int) error {
	var shortfalls []string
	for _, w := range pool {
		bal, err := client.BalanceAt(ctx, w.Address(), nil)
		if err != nil {
			return fmt.Errorf("funding: BalanceAt %s: %w", w.Address().Hex(), err)
		}
		if bal.Cmp(nativeValue) < 0 {
			shortfalls = append(shortfalls, w.Address().Hex())
		}
	}
	if len(shortfalls) > 0 {
		return fmt.Errorf("funding: balance shortfall for wallets: %s", strings.Join(shortfalls, ", "))
	}
	return nil
}

// chunkWallets splits pool into consecutive slices of at most size elements.
func chunkWallets(pool []*wallet.Wallet, size int) [][]*wallet.Wallet {
	if size <= 0 {
		size = 1
	}
	var chunks [][]*wallet.Wallet
	for i := 0; i < len(pool); i += size {
		end := i + size
		if end > len(pool) {
			end = len(pool)
		}
		chunks = append(chunks, pool[i:end])
	}
	return chunks
}

// min64 returns the smaller of a and b.
func min64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
