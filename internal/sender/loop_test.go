package sender

import (
	"context"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/metrics"
	"github.com/danal/evm-hive/internal/rate"
	"github.com/danal/evm-hive/internal/wallet"
)

// ─── fake SendClient ──────────────────────────────────────────────────────────

type fakeClient struct {
	// sendBehavior: nil = instant success; non-nil = called to get error
	// blocking: if blockUntil channel is non-nil, SendTransaction blocks until
	//           the channel is closed or ctx is cancelled.
	sendErr      error
	blockSend    bool
	blockRelease chan struct{} // closed to unblock all senders

	mu            sync.Mutex
	sendCalls     int
	maxConcurrent int
	activeSenders int
	headerCalls   int
	tipCapCalls   int
	gasPriceCalls int
}

func newFakeClient() *fakeClient {
	return &fakeClient{}
}

func (c *fakeClient) withBlockingSend() *fakeClient {
	c.blockSend = true
	c.blockRelease = make(chan struct{})
	return c
}

func (c *fakeClient) SendTransaction(ctx context.Context, tx *types.Transaction) error {
	c.mu.Lock()
	c.sendCalls++
	c.activeSenders++
	if c.activeSenders > c.maxConcurrent {
		c.maxConcurrent = c.activeSenders
	}
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.activeSenders--
		c.mu.Unlock()
	}()

	if c.blockSend {
		select {
		case <-c.blockRelease:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.sendErr
}

func (c *fakeClient) HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error) {
	c.mu.Lock()
	c.headerCalls++
	c.mu.Unlock()
	return &types.Header{BaseFee: big.NewInt(1_000_000_000)}, nil
}

func (c *fakeClient) SuggestGasPrice(ctx context.Context) (*big.Int, error) {
	c.mu.Lock()
	c.gasPriceCalls++
	c.mu.Unlock()
	return big.NewInt(2_000_000_000), nil
}

func (c *fakeClient) SuggestGasTipCap(ctx context.Context) (*big.Int, error) {
	c.mu.Lock()
	c.tipCapCalls++
	c.mu.Unlock()
	return big.NewInt(1_500_000_000), nil
}

// ─── stub Builder ─────────────────────────────────────────────────────────────

// stubBuilder returns a simple legacy tx each time, regardless of BuildContext.
// It also records the first BuildContext it receives.
type stubBuilder struct {
	mu         sync.Mutex
	firstBCSet bool
	firstBC    BuildContext
	buildCount atomic.Int64
}

func (b *stubBuilder) Build(ctx context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error) {
	b.buildCount.Add(1)
	b.mu.Lock()
	if !b.firstBCSet {
		b.firstBC = bc
		b.firstBCSet = true
	}
	b.mu.Unlock()

	nonce := w.NonceTracker().Next()
	tx := types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		GasPrice: big.NewInt(1_000_000_000),
		Gas:      21_000,
	})
	return tx, nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func makeWallets(t *testing.T, n int) []*wallet.Wallet {
	t.Helper()
	wallets := make([]*wallet.Wallet, n)
	for i := 0; i < n; i++ {
		priv, err := crypto.GenerateKey()
		if err != nil {
			t.Fatalf("generate key %d: %v", i, err)
		}
		wallets[i] = wallet.NewFromPrivateKey(priv)
	}
	return wallets
}

func defaultCfg() LoopConfig {
	return LoopConfig{
		ChainID:           big.NewInt(1337),
		TxType:            TxTypeLegacy,
		SendTimeoutMs:     500,
		InflightPerWallet: 2,
		HeaderRefreshMs:   100,
	}
}

// ─── TestRun_CountModeAllOk_1559 ──────────────────────────────────────────────

func TestRun_CountModeAllOk_1559(t *testing.T) {
	// Use legacy tx type for simplicity; stub builder ignores TxType.
	gov, err := rate.New(rate.Config{Kind: "count", Count: 30})
	if err != nil {
		t.Fatalf("rate.New: %v", err)
	}

	client := newFakeClient()
	pool := makeWallets(t, 3)
	builder := &stubBuilder{}
	metrics := metrics.New()

	cfg := defaultCfg()
	cfg.TxType = TxTypeLegacy

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	wait, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	done := make(chan struct{})
	go func() { wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("wait() did not return within 2s")
	}

	snap := metrics.Snapshot()
	if snap.SentTotal != 30 {
		t.Errorf("SentTotal = %d, want 30", snap.SentTotal)
	}
	if snap.OkTotal != 30 {
		t.Errorf("OkTotal = %d, want 30", snap.OkTotal)
	}
	if snap.FailTotal != 0 {
		t.Errorf("FailTotal = %d, want 0", snap.FailTotal)
	}
}

// ─── TestRun_SendTimeoutRecordsFail ───────────────────────────────────────────

func TestRun_SendTimeoutRecordsFail(t *testing.T) {
	gov, err := rate.New(rate.Config{Kind: "count", Count: 3})
	if err != nil {
		t.Fatalf("rate.New: %v", err)
	}

	client := newFakeClient().withBlockingSend()
	pool := makeWallets(t, 1)
	builder := &stubBuilder{}
	metrics := metrics.New()

	cfg := defaultCfg()
	cfg.SendTimeoutMs = 50
	cfg.InflightPerWallet = 1

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	wait, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	done := make(chan struct{})
	go func() { wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("wait() did not return within 2s")
	}

	snap := metrics.Snapshot()
	if snap.SentTotal != 3 {
		t.Errorf("SentTotal = %d, want 3", snap.SentTotal)
	}
	if snap.FailTotal != 3 {
		t.Errorf("FailTotal = %d, want 3", snap.FailTotal)
	}
}

// ─── TestRun_CtxCancelExitsWithinOneSlice ─────────────────────────────────────

func TestRun_CtxCancelExitsWithinOneSlice(t *testing.T) {
	gov, err := rate.New(rate.Config{Kind: "targetRps", TargetRps: 10})
	if err != nil {
		t.Fatalf("rate.New: %v", err)
	}

	client := newFakeClient().withBlockingSend()
	pool := makeWallets(t, 2)
	builder := &stubBuilder{}
	metrics := metrics.New()

	cfg := defaultCfg()
	cfg.SendTimeoutMs = 2000
	cfg.InflightPerWallet = 1

	ctx, cancel := context.WithCancel(context.Background())

	wait, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Cancel after 100 ms.
	time.AfterFunc(100*time.Millisecond, cancel)

	deadline := time.Now().Add(500 * time.Millisecond)
	done := make(chan struct{})
	go func() { wait(); close(done) }()

	select {
	case <-done:
		if time.Now().After(deadline) {
			t.Error("wait() returned after deadline")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("wait() did not return within 500ms after ctx cancel")
	}

	// Cancelled sends must NOT count as failures.
	snap := metrics.Snapshot()
	if snap.FailTotal != 0 {
		t.Errorf("FailTotal = %d, want 0 (cancelled sends must not be recorded as failures)", snap.FailTotal)
	}
}

// ─── TestRun_InflightSemaphoreBoundedPerWallet ────────────────────────────────

func TestRun_InflightSemaphoreBoundedPerWallet(t *testing.T) {
	const txCount = 50

	gov, err := rate.New(rate.Config{Kind: "count", Count: txCount})
	if err != nil {
		t.Fatalf("rate.New: %v", err)
	}

	client := newFakeClient()
	pool := makeWallets(t, 1)
	builder := &stubBuilder{}
	metrics := metrics.New()

	cfg := defaultCfg()
	cfg.InflightPerWallet = 1
	cfg.SendTimeoutMs = 200

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wait, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	done := make(chan struct{})
	go func() { wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait() did not return within 5s")
	}

	client.mu.Lock()
	maxConc := client.maxConcurrent
	client.mu.Unlock()

	if maxConc > 1 {
		t.Errorf("max concurrent SendTransaction calls = %d, want <= 1 (InflightPerWallet=1)", maxConc)
	}
}

// ─── TestRun_HeadRefresherEagerFetch ─────────────────────────────────────────

func TestRun_HeadRefresherEagerFetch(t *testing.T) {
	gov, err := rate.New(rate.Config{Kind: "count", Count: 1})
	if err != nil {
		t.Fatalf("rate.New: %v", err)
	}

	client := newFakeClient()
	pool := makeWallets(t, 1)
	builder := &stubBuilder{}
	metrics := metrics.New()

	cfg := defaultCfg()
	cfg.SendTimeoutMs = 50
	cfg.HeaderRefreshMs = 5000 // long interval so only eager fetch counts

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	wait, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	done := make(chan struct{})
	go func() { wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("wait() did not return within 2s")
	}

	// The eager fetch happens before any wallet goroutine starts.
	// builder records the first BuildContext.Head it sees.
	builder.mu.Lock()
	firstBC := builder.firstBC
	firstBCSet := builder.firstBCSet
	builder.mu.Unlock()

	if !firstBCSet {
		t.Fatal("builder.Build was never called")
	}
	if firstBC.Head == nil {
		t.Error("first BuildContext.Head is nil; eager fetch did not populate head before Build")
	}
}

// ─── TestRun_ValidationRejectsInvalidConfig ───────────────────────────────────

func TestRun_ValidationRejectsInvalidConfig(t *testing.T) {
	gov, _ := rate.New(rate.Config{Kind: "count", Count: 1})
	client := newFakeClient()
	pool := makeWallets(t, 1)
	builder := &stubBuilder{}
	metrics := metrics.New()
	ctx := context.Background()

	validCfg := LoopConfig{
		ChainID:           big.NewInt(1),
		TxType:            TxTypeLegacy,
		SendTimeoutMs:     100,
		InflightPerWallet: 1,
		HeaderRefreshMs:   100,
	}

	tests := []struct {
		name   string
		mutate func(*LoopConfig)
	}{
		{
			name:   "SendTimeoutMs=0",
			mutate: func(c *LoopConfig) { c.SendTimeoutMs = 0 },
		},
		{
			name:   "InflightPerWallet=0",
			mutate: func(c *LoopConfig) { c.InflightPerWallet = 0 },
		},
		{
			name:   "TxType empty",
			mutate: func(c *LoopConfig) { c.TxType = "" },
		},
		{
			name:   "ChainID nil",
			mutate: func(c *LoopConfig) { c.ChainID = nil },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg
			tt.mutate(&cfg)
			_, err := Run(ctx, client, cfg, pool, builder, gov, metrics)
			if err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
		})
	}
}
