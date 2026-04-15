package funding

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/multicall3"
	"github.com/danal/evm-hive/internal/wallet"
)

// ---------------------------------------------------------------------------
// fakeClient — an RPCClient implementation for testing.
// ---------------------------------------------------------------------------

type sentTx struct {
	tx *types.Transaction
}

type fakeClient struct {
	mu sync.Mutex

	// Sent transactions accumulate here.
	sent []sentTx

	// Hooks — set per test to override default behaviour.
	OnSendTransaction    func(tx *types.Transaction) error
	OnEstimateGas        func(call ethereum.CallMsg) (uint64, error)
	OnBalanceAt          func(account common.Address) (*big.Int, error)
	OnTransactionReceipt func(txHash common.Hash) (*types.Receipt, error)

	// Fields returned by default helpers.
	chainID     *big.Int
	nativeValue *big.Int // used in default BalanceAt
}

func newFakeClient(nativeValue *big.Int) *fakeClient {
	return &fakeClient{
		chainID:     big.NewInt(1),
		nativeValue: nativeValue,
	}
}

func (f *fakeClient) ChainID(_ context.Context) (*big.Int, error) {
	return f.chainID, nil
}

func (f *fakeClient) PendingNonceAt(_ context.Context, _ common.Address) (uint64, error) {
	return 0, nil
}

func (f *fakeClient) SuggestGasPrice(_ context.Context) (*big.Int, error) {
	return big.NewInt(1e9), nil
}

func (f *fakeClient) SuggestGasTipCap(_ context.Context) (*big.Int, error) {
	return big.NewInt(1e9), nil
}

func (f *fakeClient) EstimateGas(_ context.Context, call ethereum.CallMsg) (uint64, error) {
	if f.OnEstimateGas != nil {
		return f.OnEstimateGas(call)
	}
	return 21_000, nil
}

func (f *fakeClient) BalanceAt(_ context.Context, account common.Address, _ *big.Int) (*big.Int, error) {
	if f.OnBalanceAt != nil {
		return f.OnBalanceAt(account)
	}
	// Return nativeValue by default — sufficient balance.
	return new(big.Int).Set(f.nativeValue), nil
}

func (f *fakeClient) SendTransaction(_ context.Context, tx *types.Transaction) error {
	f.mu.Lock()
	f.sent = append(f.sent, sentTx{tx: tx})
	f.mu.Unlock()
	if f.OnSendTransaction != nil {
		return f.OnSendTransaction(tx)
	}
	return nil
}

func (f *fakeClient) TransactionReceipt(_ context.Context, txHash common.Hash) (*types.Receipt, error) {
	if f.OnTransactionReceipt != nil {
		return f.OnTransactionReceipt(txHash)
	}
	return &types.Receipt{Status: 1, TxHash: txHash}, nil
}

func (f *fakeClient) HeaderByNumber(_ context.Context, _ *big.Int) (*types.Header, error) {
	return &types.Header{BaseFee: big.NewInt(1e9)}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// makeMasterKey returns a deterministic test private key.
func makeMasterKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	pk, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pk
}

// makePool returns n fresh wallets.
func makePool(t *testing.T, n int) []*wallet.Wallet {
	t.Helper()
	ws, err := wallet.Generate("test-seed-funding", n)
	if err != nil {
		t.Fatalf("wallet.Generate: %v", err)
	}
	return ws
}

// baseCfg returns a FundingConfig suitable for tests (multicall path).
func baseCfg(threshold int) config.FundingConfig {
	return config.FundingConfig{
		NativeValue:        "1000000000000000000", // 1 ETH in wei
		MulticallAddress:   multicall3.Address.Hex(),
		MaxGasPerBatch:     8_000_000,
		MulticallThreshold: threshold,
	}
}

// ---------------------------------------------------------------------------
// Batch boundary tests — pool sizes around the 250 cap.
// ---------------------------------------------------------------------------

func runBatchTest(t *testing.T, poolSize int, expectedBatches int, expectedLastLen int) {
	t.Helper()
	nativeValue := new(big.Int)
	nativeValue.SetString("1000000000000000000", 10)

	fc := newFakeClient(nativeValue)
	// EstimateGas returns 21_000 → gasFit = (8_000_000-40_000)/21_000 ≈ 378 → capped at 250.
	pool := makePool(t, poolSize)
	pk := makeMasterKey(t)
	cfg := baseCfg(0) // threshold=0 → all go through multicall path

	err := Fund(context.Background(), fc, cfg, pk, pool, "legacy")
	if err != nil {
		t.Fatalf("Fund: %v", err)
	}

	// Count multicall txs.
	sel := multicall3.Selector()
	var batches []sentTx
	for _, s := range fc.sent {
		d := s.tx.Data()
		if len(d) >= 4 {
			match := true
			for i := 0; i < 4; i++ {
				if d[i] != sel[i] {
					match = false
					break
				}
			}
			if match {
				batches = append(batches, s)
			}
		}
	}

	if len(batches) != expectedBatches {
		t.Errorf("expected %d multicall batches, got %d", expectedBatches, len(batches))
	}
}

func TestBatchBoundary_250(t *testing.T) {
	// 250 wallets → 1 batch of 250.
	runBatchTest(t, 250, 1, 250)
}

func TestBatchBoundary_251(t *testing.T) {
	// 251 wallets → 2 batches (250 + 1).
	runBatchTest(t, 251, 2, 1)
}

func TestBatchBoundary_500(t *testing.T) {
	// 500 wallets → 2 batches of 250.
	runBatchTest(t, 500, 2, 250)
}

func TestBatchBoundary_501(t *testing.T) {
	// 501 wallets → 3 batches (250 + 250 + 1).
	runBatchTest(t, 501, 3, 1)
}

// ---------------------------------------------------------------------------
// TestGasFitCapsBatchSize
// ---------------------------------------------------------------------------

func TestGasFitCapsBatchSize(t *testing.T) {
	// EstimateGas on the 10-call trial returns 10 * 800_000 = 8_000_000.
	// perCallGas = 8_000_000 / 10 = 800_000
	// batchCountCap = (8_000_000 - 40_000) / 800_000 = 7_960_000 / 800_000 = 9 (integer division)
	// batchSize = min(250, 9) = 9
	// pool of 250 → ceil(250/9) batches
	// 250 / 9 = 27 remainder 7 → 28 batches (27 of 9 + 1 of 7)

	const perCallGas = uint64(800_000)
	const trialEstimate = 10 * perCallGas
	const maxGas = uint64(8_000_000)
	expectedBatchCountCap := (maxGas - multicallBaseGas) / perCallGas // = 9
	expectedBatchSize := min64(config.MulticallBatchCap, expectedBatchCountCap)

	const poolSize = 250
	expectedBatches := (poolSize + int(expectedBatchSize) - 1) / int(expectedBatchSize)

	nativeValue := new(big.Int)
	nativeValue.SetString("1000000000000000000", 10)

	fc := newFakeClient(nativeValue)
	fc.OnEstimateGas = func(call ethereum.CallMsg) (uint64, error) {
		// For the 10-call trial the calldata will be non-nil with selector.
		// Return trial estimate when data is non-nil (multicall probe or batch tx).
		if len(call.Data) > 0 {
			return trialEstimate, nil
		}
		return 21_000, nil
	}

	pool := makePool(t, poolSize)
	pk := makeMasterKey(t)
	cfg := config.FundingConfig{
		NativeValue:        "1000000000000000000",
		MulticallAddress:   multicall3.Address.Hex(),
		MaxGasPerBatch:     maxGas,
		MulticallThreshold: 0,
	}

	err := Fund(context.Background(), fc, cfg, pk, pool, "legacy")
	if err != nil {
		t.Fatalf("Fund: %v", err)
	}

	sel := multicall3.Selector()
	var batchTxs []sentTx
	for _, s := range fc.sent {
		d := s.tx.Data()
		if len(d) >= 4 {
			match := true
			for i := 0; i < 4; i++ {
				if d[i] != sel[i] {
					match = false
					break
				}
			}
			if match {
				batchTxs = append(batchTxs, s)
			}
		}
	}

	if len(batchTxs) != expectedBatches {
		t.Errorf("batchCountCap=%d batchSize=%d: expected %d batches for pool=%d, got %d",
			expectedBatchCountCap, expectedBatchSize, expectedBatches, poolSize, len(batchTxs))
	}
}

// ---------------------------------------------------------------------------
// TestDirectTransferPath
// ---------------------------------------------------------------------------

func TestDirectTransferPath(t *testing.T) {
	// pool size 5, MulticallThreshold=10 → direct transfers, no multicall.
	nativeValue := new(big.Int)
	nativeValue.SetString("1000000000000000000", 10)

	fc := newFakeClient(nativeValue)
	pool := makePool(t, 5)
	pk := makeMasterKey(t)
	cfg := config.FundingConfig{
		NativeValue:        "1000000000000000000",
		MulticallAddress:   multicall3.Address.Hex(),
		MaxGasPerBatch:     8_000_000,
		MulticallThreshold: 10,
	}

	err := Fund(context.Background(), fc, cfg, pk, pool, "legacy")
	if err != nil {
		t.Fatalf("Fund: %v", err)
	}

	// Should be exactly 5 transactions, none with multicall selector.
	if len(fc.sent) != 5 {
		t.Errorf("expected 5 direct txs, got %d", len(fc.sent))
	}

	sel := multicall3.Selector()
	for i, s := range fc.sent {
		d := s.tx.Data()
		if len(d) >= 4 {
			match := true
			for j := 0; j < 4; j++ {
				if d[j] != sel[j] {
					match = false
					break
				}
			}
			if match {
				t.Errorf("tx %d unexpectedly has multicall selector", i)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// TestPostFundingBalanceShortfall
// ---------------------------------------------------------------------------

func TestPostFundingBalanceShortfall(t *testing.T) {
	nativeValue := new(big.Int)
	nativeValue.SetString("1000000000000000000", 10)

	pool := makePool(t, 3)
	targetAddr := pool[1].Address()

	fc := newFakeClient(nativeValue)
	fc.OnBalanceAt = func(account common.Address) (*big.Int, error) {
		if account == targetAddr {
			// Return nativeValue - 1.
			return new(big.Int).Sub(nativeValue, big.NewInt(1)), nil
		}
		return new(big.Int).Set(nativeValue), nil
	}

	pk := makeMasterKey(t)
	cfg := config.FundingConfig{
		NativeValue:        "1000000000000000000",
		MulticallAddress:   multicall3.Address.Hex(),
		MaxGasPerBatch:     8_000_000,
		MulticallThreshold: 10, // pool=3 < 10 → direct path
	}

	err := Fund(context.Background(), fc, cfg, pk, pool, "legacy")
	if err == nil {
		t.Fatal("expected error for balance shortfall, got nil")
	}
	if !strings.Contains(err.Error(), targetAddr.Hex()) {
		t.Errorf("error should mention address %s, got: %v", targetAddr.Hex(), err)
	}
}

// ---------------------------------------------------------------------------
// TestMulticallReceiptStatusZero
// ---------------------------------------------------------------------------

func TestMulticallReceiptStatusZero(t *testing.T) {
	nativeValue := new(big.Int)
	nativeValue.SetString("1000000000000000000", 10)

	fc := newFakeClient(nativeValue)

	// Make the first batch receipt return status 0.
	firstBatch := true
	fc.OnTransactionReceipt = func(txHash common.Hash) (*types.Receipt, error) {
		if firstBatch {
			firstBatch = false
			return &types.Receipt{Status: 0, TxHash: txHash}, nil
		}
		return &types.Receipt{Status: 1, TxHash: txHash}, nil
	}

	// pool size 20 > MulticallThreshold=5, so multicall path is used.
	pool := makePool(t, 20)
	pk := makeMasterKey(t)
	cfg := config.FundingConfig{
		NativeValue:        "1000000000000000000",
		MulticallAddress:   multicall3.Address.Hex(),
		MaxGasPerBatch:     8_000_000,
		MulticallThreshold: 5, // pool=20 > 5 → multicall path
	}

	err := Fund(context.Background(), fc, cfg, pk, pool, "legacy")
	if err == nil {
		t.Fatal("expected error for status=0 receipt, got nil")
	}
	// Error should mention batch 0.
	if !strings.Contains(err.Error(), "batch 0") {
		t.Errorf("error should mention 'batch 0', got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// TestWaitForReceiptPolls
// ---------------------------------------------------------------------------

// TestWaitForReceiptPolls verifies that waitForReceipt retries on NotFound and
// succeeds once the receipt becomes available.
func TestWaitForReceiptPolls(t *testing.T) {
	var callCount atomic.Int32
	hash := common.HexToHash("0xdeadbeef")

	fc := newFakeClient(big.NewInt(1e18))
	fc.OnTransactionReceipt = func(txHash common.Hash) (*types.Receipt, error) {
		n := callCount.Add(1)
		if n <= 3 {
			return nil, errors.New("not found")
		}
		return &types.Receipt{Status: 1, TxHash: txHash}, nil
	}

	receipt, err := waitForReceipt(context.Background(), fc, hash, 10*time.Millisecond, 5*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receipt.Status != 1 {
		t.Errorf("receipt.Status = %d, want 1", receipt.Status)
	}
	if callCount.Load() < 4 {
		t.Errorf("expected at least 4 calls (3 NotFound + 1 success), got %d", callCount.Load())
	}
}

// TestWaitForReceiptTimeout verifies that waitForReceipt returns an error when
// the receipt never appears within the timeout.
func TestWaitForReceiptTimeout(t *testing.T) {
	hash := common.HexToHash("0xdeadbeef")

	fc := newFakeClient(big.NewInt(1e18))
	fc.OnTransactionReceipt = func(txHash common.Hash) (*types.Receipt, error) {
		return nil, errors.New("not found")
	}

	_, err := waitForReceipt(context.Background(), fc, hash, 10*time.Millisecond, 50*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Errorf("error should mention timeout, got: %v", err)
	}
}
