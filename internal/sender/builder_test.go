package sender

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/wallet"
)

// testChainID is a fixed chain ID used in all builder tests.
var testChainID = big.NewInt(1337)

// testHead returns a fake *types.Header with a non-nil BaseFee, suitable for
// EIP-1559 builds.
func testHead() *types.Header {
	return &types.Header{BaseFee: big.NewInt(1_000_000_000)} // 1 gwei
}

// testBuildContext1559 returns a BuildContext configured for EIP-1559.
func testBuildContext1559() BuildContext {
	return BuildContext{
		ChainID:   testChainID,
		TxType:    TxTypeEIP1559,
		Head:      testHead(),
		GasTipCap: big.NewInt(1_500_000_000), // 1.5 gwei tip
		GasPrice:  big.NewInt(2_000_000_000),
	}
}

// testBuildContextLegacy returns a BuildContext configured for legacy txs.
func testBuildContextLegacy() BuildContext {
	return BuildContext{
		ChainID:  testChainID,
		TxType:   TxTypeLegacy,
		Head:     testHead(),
		GasPrice: big.NewInt(2_000_000_000),
	}
}

// newTestWallet creates a wallet from a freshly generated private key.
func newTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	priv, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return wallet.NewFromPrivateKey(priv)
}

// ─── TestBuilderFactoryUnknownKind ───────────────────────────────────────────

func TestBuilderFactoryUnknownKind(t *testing.T) {
	_, err := NewBuilder(config.TxModeConfig{Kind: "foo"})
	if err == nil {
		t.Fatal("expected error for unknown kind, got nil")
	}
}

// ─── eth_transfer ────────────────────────────────────────────────────────────

func ethTransferCfg() config.TxModeConfig {
	return config.TxModeConfig{
		Kind: "eth_transfer",
		Params: map[string]any{
			"to":    "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045",
			"value": "1000000000000000000", // 1 ETH
		},
	}
}

func TestEthTransferBuilderBasic1559(t *testing.T) {
	b, err := NewBuilder(ethTransferCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContext1559())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.DynamicFeeTxType {
		t.Errorf("tx.Type() = %d, want DynamicFeeTxType (%d)", tx.Type(), types.DynamicFeeTxType)
	}
	if tx.To() == nil {
		t.Fatal("tx.To() is nil, want non-nil for eth transfer")
	}
	if tx.Value().Cmp(big.NewInt(1_000_000_000_000_000_000)) != 0 {
		t.Errorf("tx.Value() = %s, want 1e18", tx.Value())
	}
	if tx.Gas() != 21_000 {
		t.Errorf("tx.Gas() = %d, want 21000", tx.Gas())
	}
}

func TestEthTransferBuilderBasicLegacy(t *testing.T) {
	b, err := NewBuilder(ethTransferCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContextLegacy())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.LegacyTxType {
		t.Errorf("tx.Type() = %d, want LegacyTxType (%d)", tx.Type(), types.LegacyTxType)
	}
	if tx.Gas() != 21_000 {
		t.Errorf("tx.Gas() = %d, want 21000", tx.Gas())
	}
}

func TestEthTransferBuilderMissingParams(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
		key    string
	}{
		{"missing to", map[string]any{"value": "1"}, "to"},
		{"missing value", map[string]any{"to": "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045"}, "value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewBuilder(config.TxModeConfig{Kind: "eth_transfer", Params: tt.params})
			if err == nil {
				t.Fatalf("expected error for missing %q, got nil", tt.key)
			}
		})
	}
}

// ─── erc20_transfer ──────────────────────────────────────────────────────────

func erc20Cfg() config.TxModeConfig {
	return config.TxModeConfig{
		Kind: "erc20_transfer",
		Params: map[string]any{
			"contract": "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48",
			"to":       "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045",
			"amount":   "1000000",
		},
	}
}

func TestERC20Selector(t *testing.T) {
	want := [4]byte{0xa9, 0x05, 0x9c, 0xbb}
	got := [4]byte(erc20TransferSelector)
	if got != want {
		t.Errorf("erc20TransferSelector = %x, want %x", got, want)
	}
}

func TestERC20TransferBuilderBasic1559(t *testing.T) {
	b, err := NewBuilder(erc20Cfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContext1559())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.DynamicFeeTxType {
		t.Errorf("tx.Type() = %d, want DynamicFeeTxType", tx.Type())
	}
	if tx.To() == nil {
		t.Fatal("tx.To() is nil, want contract address")
	}
	if tx.Value().Sign() != 0 {
		t.Errorf("tx.Value() = %s, want 0", tx.Value())
	}
	if tx.Gas() != 100_000 {
		t.Errorf("tx.Gas() = %d, want 100000", tx.Gas())
	}
	// First 4 bytes must be the transfer selector 0xa9059cbb.
	data := tx.Data()
	if len(data) < 4 {
		t.Fatalf("tx.Data() too short: %d bytes", len(data))
	}
	if data[0] != 0xa9 || data[1] != 0x05 || data[2] != 0x9c || data[3] != 0xbb {
		t.Errorf("selector = %x, want a9059cbb", data[:4])
	}
}

func TestERC20TransferBuilderBasicLegacy(t *testing.T) {
	b, err := NewBuilder(erc20Cfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContextLegacy())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.LegacyTxType {
		t.Errorf("tx.Type() = %d, want LegacyTxType", tx.Type())
	}
}

func TestERC20TransferBuilderMissingParams(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
	}{
		{"missing contract", map[string]any{"to": "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045", "amount": "1"}},
		{"missing to", map[string]any{"contract": "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48", "amount": "1"}},
		{"missing amount", map[string]any{"contract": "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48", "to": "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewBuilder(config.TxModeConfig{Kind: "erc20_transfer", Params: tt.params})
			if err == nil {
				t.Fatalf("expected error for params %v, got nil", tt.params)
			}
		})
	}
}

// ─── raw_call ────────────────────────────────────────────────────────────────

func rawCallCfg() config.TxModeConfig {
	return config.TxModeConfig{
		Kind: "raw_call",
		Params: map[string]any{
			"to":   "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045",
			"data": "0xdeadbeef",
		},
	}
}

func TestRawCallBuilderBasic1559(t *testing.T) {
	b, err := NewBuilder(rawCallCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContext1559())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.DynamicFeeTxType {
		t.Errorf("tx.Type() = %d, want DynamicFeeTxType", tx.Type())
	}
	if tx.Gas() != 300_000 {
		t.Errorf("tx.Gas() = %d, want 300000 (default)", tx.Gas())
	}
	if string(tx.Data()) != "\xde\xad\xbe\xef" {
		t.Errorf("tx.Data() = %x, want deadbeef", tx.Data())
	}
}

func TestRawCallBuilderBasicLegacy(t *testing.T) {
	b, err := NewBuilder(rawCallCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContextLegacy())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.LegacyTxType {
		t.Errorf("tx.Type() = %d, want LegacyTxType", tx.Type())
	}
}

func TestRawCallBuilderCustomGas(t *testing.T) {
	cfg := config.TxModeConfig{
		Kind: "raw_call",
		Params: map[string]any{
			"to":   "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045",
			"data": "0x",
			"gas":  "500000",
		},
	}
	b, err := NewBuilder(cfg)
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContext1559())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Gas() != 500_000 {
		t.Errorf("tx.Gas() = %d, want 500000", tx.Gas())
	}
}

func TestRawCallBuilderMissingParams(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
	}{
		{"missing to", map[string]any{"data": "0xdeadbeef"}},
		{"missing data", map[string]any{"to": "0xd8dA6BF26964aF9D7eEd9e03E53415D37aA96045"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewBuilder(config.TxModeConfig{Kind: "raw_call", Params: tt.params})
			if err == nil {
				t.Fatalf("expected error for params %v, got nil", tt.params)
			}
		})
	}
}

// ─── deploy ──────────────────────────────────────────────────────────────────

func deployCfg() config.TxModeConfig {
	return config.TxModeConfig{
		Kind: "deploy",
		Params: map[string]any{
			"bytecode": "0x6080604052",
		},
	}
}

func TestDeployBuilderBasic1559(t *testing.T) {
	b, err := NewBuilder(deployCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContext1559())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.DynamicFeeTxType {
		t.Errorf("tx.Type() = %d, want DynamicFeeTxType", tx.Type())
	}
	// Contract creation: To must be nil.
	if tx.To() != nil {
		t.Errorf("tx.To() = %s, want nil for contract creation", tx.To().Hex())
	}
	if tx.Gas() != 3_000_000 {
		t.Errorf("tx.Gas() = %d, want 3000000", tx.Gas())
	}
	if len(tx.Data()) == 0 {
		t.Error("tx.Data() is empty, want bytecode")
	}
}

func TestDeployBuilderBasicLegacy(t *testing.T) {
	b, err := NewBuilder(deployCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	tx, err := b.Build(context.Background(), w, testBuildContextLegacy())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tx.Type() != types.LegacyTxType {
		t.Errorf("tx.Type() = %d, want LegacyTxType", tx.Type())
	}
	if tx.To() != nil {
		t.Errorf("tx.To() = %s, want nil for contract creation", tx.To().Hex())
	}
}

func TestDeployBuilderMissingParams(t *testing.T) {
	_, err := NewBuilder(config.TxModeConfig{Kind: "deploy", Params: map[string]any{}})
	if err == nil {
		t.Fatal("expected error for missing bytecode, got nil")
	}
}

// ─── TestNonceFromTracker ─────────────────────────────────────────────────────

func TestNonceFromTracker(t *testing.T) {
	b, err := NewBuilder(ethTransferCfg())
	if err != nil {
		t.Fatalf("NewBuilder: %v", err)
	}
	w := newTestWallet(t)
	bc := testBuildContext1559()

	tx0, err := b.Build(context.Background(), w, bc)
	if err != nil {
		t.Fatalf("Build[0]: %v", err)
	}
	tx1, err := b.Build(context.Background(), w, bc)
	if err != nil {
		t.Fatalf("Build[1]: %v", err)
	}

	if tx0.Nonce() != 0 {
		t.Errorf("first tx nonce = %d, want 0", tx0.Nonce())
	}
	if tx1.Nonce() != 1 {
		t.Errorf("second tx nonce = %d, want 1", tx1.Nonce())
	}
}
