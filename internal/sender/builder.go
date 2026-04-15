package sender

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/wallet"
)

// Builder constructs an unsigned transaction for a given wallet and fee context.
// Signing is the caller's responsibility.
type Builder interface {
	Build(ctx context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error)
	// HasStaticFees reports whether both gas limit and gas price overrides are
	// set on this builder.  When true, the caller can skip the head/fee
	// refresher goroutine for maximum throughput.
	HasStaticFees() bool
}

// BuildContext carries per-build fee and chain parameters.
type BuildContext struct {
	ChainID   *big.Int
	TxType    string        // TxTypeEIP1559 or TxTypeLegacy
	Head      *types.Header // recent head; used for baseFee in 1559
	GasTipCap *big.Int      // SuggestGasTipCap result, for 1559
	GasPrice  *big.Int      // SuggestGasPrice result, for legacy
}

// gasOverrides carries optional per-builder gas overrides parsed from params.
// A nil pointer means "not overridden — use network hint".
type gasOverrides struct {
	GasLimit *uint64  // if set, skip EstimateGas
	GasPrice *big.Int // if set, skip SuggestGasPrice / SuggestGasTipCap
	TxType   string   // "", TxTypeEIP1559, or TxTypeLegacy; empty → defer to BuildContext.TxType
}

// hasStaticFees returns true when both overrides are present.
func (g *gasOverrides) hasStaticFees() bool {
	return g != nil && g.GasLimit != nil && g.GasPrice != nil
}

// parseGasOverrides extracts optional gas and gasPrice from params.
//   - params.gas: integer or decimal string; 0 or absent → nil
//   - params.gasPrice: decimal string; absent → nil
func parseGasOverrides(params map[string]any) (*gasOverrides, error) {
	var g gasOverrides

	// gas: accept int or string
	if v, ok := params["gas"]; ok {
		var gasVal uint64
		switch tv := v.(type) {
		case int:
			if tv <= 0 {
				break
			}
			gasVal = uint64(tv)
		case int64:
			if tv <= 0 {
				break
			}
			gasVal = uint64(tv)
		case uint64:
			gasVal = tv
		case string:
			if tv != "" && tv != "0" {
				n := new(big.Int)
				if _, ok2 := n.SetString(tv, 10); !ok2 {
					return nil, fmt.Errorf("sender: params.gas: invalid decimal integer %q", tv)
				}
				gasVal = n.Uint64()
			}
		default:
			return nil, fmt.Errorf("sender: params.gas: expected integer or string, got %T", v)
		}
		if gasVal > 0 {
			g.GasLimit = &gasVal
		}
	}

	// gasPrice: decimal string
	if v, ok := params["gasPrice"]; ok {
		s, ok2 := v.(string)
		if !ok2 {
			return nil, fmt.Errorf("sender: params.gasPrice: expected string, got %T", v)
		}
		if s != "" {
			n := new(big.Int)
			if _, ok3 := n.SetString(s, 10); !ok3 {
				return nil, fmt.Errorf("sender: params.gasPrice: invalid decimal integer %q", s)
			}
			g.GasPrice = n
		}
	}

	// txType: optional string, "eip1559" or "legacy"
	if v, ok := params["txType"]; ok {
		s, ok2 := v.(string)
		if !ok2 {
			return nil, fmt.Errorf("sender: params.txType: expected string, got %T", v)
		}
		switch s {
		case "", TxTypeEIP1559, TxTypeLegacy:
			g.TxType = s
		default:
			return nil, fmt.Errorf("sender: params.txType: expected %q or %q, got %q", TxTypeEIP1559, TxTypeLegacy, s)
		}
	}

	return &g, nil
}

// NewBuilder constructs the appropriate Builder from cfg.TxMode.
// It validates required params and parses them once so that subsequent
// Build calls are cheap (no re-parsing).
func NewBuilder(cfg config.TxModeConfig) (Builder, error) {
	switch cfg.Kind {
	case "eth_transfer":
		return newEthTransferBuilder(cfg.Params)
	case "erc20_transfer":
		return newERC20TransferBuilder(cfg.Params)
	case "raw_call":
		return newRawCallBuilder(cfg.Params)
	case "deploy":
		return newDeployBuilder(cfg.Params)
	default:
		return nil, fmt.Errorf("sender: unknown txMode.kind %q", cfg.Kind)
	}
}

// buildTx wraps the inner tx data into a *types.Transaction according to TxType.
// When go is non-nil, its fields override the BuildContext fee hints.
func buildTx(bc BuildContext, nonce uint64, defaultGas uint64, to *common.Address, value *big.Int, data []byte, go_ *gasOverrides) *types.Transaction {
	gas := defaultGas
	if go_ != nil && go_.GasLimit != nil {
		gas = *go_.GasLimit
	}
	if go_ != nil && go_.TxType != "" {
		bc.TxType = go_.TxType
	}

	if bc.TxType == TxTypeEIP1559 {
		var tip *big.Int
		var gasFeeCap *big.Int

		if go_ != nil && go_.GasPrice != nil {
			// User-supplied gasPrice: use as both tip and feeCap (single-number override).
			tip = go_.GasPrice
			gasFeeCap = go_.GasPrice
		} else {
			// Derive baseFee from the head; fall back to GasPrice if head is nil or
			// pre-London (BaseFee == nil).
			var baseFee *big.Int
			if bc.Head != nil && bc.Head.BaseFee != nil {
				baseFee = bc.Head.BaseFee
			} else {
				baseFee = bc.GasPrice
			}
			if baseFee == nil {
				baseFee = new(big.Int)
			}
			tip = bc.GasTipCap
			if tip == nil {
				tip = new(big.Int)
			}
			// maxFeePerGas = 2*baseFee + tip  (generous headroom for reorgs)
			gasFeeCap = new(big.Int).Add(new(big.Int).Mul(baseFee, big.NewInt(2)), tip)
		}

		return types.NewTx(&types.DynamicFeeTx{
			ChainID:   bc.ChainID,
			Nonce:     nonce,
			GasTipCap: tip,
			GasFeeCap: gasFeeCap,
			Gas:       gas,
			To:        to,
			Value:     value,
			Data:      data,
		})
	}

	// Legacy
	var gasPrice *big.Int
	if go_ != nil && go_.GasPrice != nil {
		gasPrice = go_.GasPrice
	} else {
		gasPrice = bc.GasPrice
		if gasPrice == nil {
			gasPrice = new(big.Int)
		}
	}
	return types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		GasPrice: gasPrice,
		Gas:      gas,
		To:       to,
		Value:    value,
		Data:     data,
	})
}

// ─── eth_transfer ────────────────────────────────────────────────────────────

type ethTransferBuilder struct {
	to        common.Address
	value     *big.Int
	overrides *gasOverrides
}

func newEthTransferBuilder(params map[string]any) (*ethTransferBuilder, error) {
	to, err := getAddress(params, "to")
	if err != nil {
		return nil, err
	}
	// Accept nativeValue as alias for value (user-facing YAML key).
	value, err := getBigIntDecimalAny(params, []string{"nativeValue", "value"}, nil)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, fmt.Errorf("sender: params.value/nativeValue: required key missing")
	}
	overrides, err := parseGasOverrides(params)
	if err != nil {
		return nil, err
	}
	return &ethTransferBuilder{to: to, value: value, overrides: overrides}, nil
}

func (b *ethTransferBuilder) Build(_ context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error) {
	// Gas limit 21 000 is the exact cost of a plain ETH transfer.
	const defaultGas = 21_000
	nonce := w.NonceTracker().Next()
	to := b.to
	return buildTx(bc, nonce, defaultGas, &to, new(big.Int).Set(b.value), nil, b.overrides), nil
}

func (b *ethTransferBuilder) HasStaticFees() bool {
	return b.overrides.hasStaticFees()
}

// ─── erc20_transfer ──────────────────────────────────────────────────────────

// erc20TransferSelector is keccak256("transfer(address,uint256)")[:4] == 0xa9059cbb.
var erc20TransferSelector = crypto.Keccak256([]byte("transfer(address,uint256)"))[:4]

type erc20TransferBuilder struct {
	contract  common.Address
	to        common.Address
	amount    *big.Int
	overrides *gasOverrides
}

func newERC20TransferBuilder(params map[string]any) (*erc20TransferBuilder, error) {
	contract, err := getAddress(params, "contract")
	if err != nil {
		return nil, err
	}
	to, err := getAddress(params, "to")
	if err != nil {
		return nil, err
	}
	amount, err := getBigIntDecimal(params, "amount", nil)
	if err != nil {
		return nil, err
	}
	if amount == nil {
		return nil, fmt.Errorf("sender: params.amount: required key missing")
	}
	overrides, err := parseGasOverrides(params)
	if err != nil {
		return nil, err
	}
	return &erc20TransferBuilder{contract: contract, to: to, amount: amount, overrides: overrides}, nil
}

func (b *erc20TransferBuilder) Build(_ context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error) {
	// Gas limit 100 000 covers typical ERC-20 transfer overhead.
	const defaultGas = 100_000

	// Encode calldata: selector ++ abi.encode(address, uint256)
	addrType, _ := abi.NewType("address", "", nil)
	uint256Type, _ := abi.NewType("uint256", "", nil)
	args := abi.Arguments{
		{Type: addrType},
		{Type: uint256Type},
	}
	encoded, err := args.Pack(b.to, b.amount)
	if err != nil {
		return nil, fmt.Errorf("sender: erc20Transfer: abi encode: %w", err)
	}
	data := append(erc20TransferSelector, encoded...)

	nonce := w.NonceTracker().Next()
	contract := b.contract
	return buildTx(bc, nonce, defaultGas, &contract, big.NewInt(0), data, b.overrides), nil
}

func (b *erc20TransferBuilder) HasStaticFees() bool {
	return b.overrides.hasStaticFees()
}

// ─── raw_call ────────────────────────────────────────────────────────────────

type rawCallBuilder struct {
	to        common.Address
	data      []byte
	value     *big.Int
	gas       uint64
	overrides *gasOverrides
}

func newRawCallBuilder(params map[string]any) (*rawCallBuilder, error) {
	to, err := getAddress(params, "to")
	if err != nil {
		return nil, err
	}
	data, err := getHexBytes(params, "data")
	if err != nil {
		return nil, err
	}
	value, err := getBigIntDecimal(params, "value", big.NewInt(0))
	if err != nil {
		return nil, err
	}
	// Default gas 300 000; allows overriding via params.gas (decimal string).
	gasBI, err := getBigIntDecimal(params, "gas", big.NewInt(300_000))
	if err != nil {
		return nil, err
	}
	overrides, err := parseGasOverrides(params)
	if err != nil {
		return nil, err
	}
	// For raw_call, params.gas also sets the default gas limit (existing behaviour).
	// parseGasOverrides may also have picked it up — that's fine, they agree.
	return &rawCallBuilder{
		to:        to,
		data:      data,
		value:     value,
		gas:       gasBI.Uint64(),
		overrides: overrides,
	}, nil
}

func (b *rawCallBuilder) Build(_ context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error) {
	nonce := w.NonceTracker().Next()
	to := b.to
	// Use b.gas as the default; parseGasOverrides may override via overrides.GasLimit.
	return buildTx(bc, nonce, b.gas, &to, new(big.Int).Set(b.value), b.data, b.overrides), nil
}

func (b *rawCallBuilder) HasStaticFees() bool {
	return b.overrides.hasStaticFees()
}

// ─── deploy ──────────────────────────────────────────────────────────────────

type deployBuilder struct {
	bytecode  []byte
	value     *big.Int
	overrides *gasOverrides
}

func newDeployBuilder(params map[string]any) (*deployBuilder, error) {
	bytecode, err := getHexBytes(params, "bytecode")
	if err != nil {
		return nil, err
	}
	value, err := getBigIntDecimal(params, "value", big.NewInt(0))
	if err != nil {
		return nil, err
	}
	overrides, err := parseGasOverrides(params)
	if err != nil {
		return nil, err
	}
	return &deployBuilder{bytecode: bytecode, value: value, overrides: overrides}, nil
}

func (b *deployBuilder) Build(_ context.Context, w *wallet.Wallet, bc BuildContext) (*types.Transaction, error) {
	// Gas limit 3 000 000: deployments are heavy and vary widely.
	const defaultGas = 3_000_000
	nonce := w.NonceTracker().Next()
	// to=nil signals contract creation.
	return buildTx(bc, nonce, defaultGas, nil, new(big.Int).Set(b.value), b.bytecode, b.overrides), nil
}

func (b *deployBuilder) HasStaticFees() bool {
	return b.overrides.hasStaticFees()
}
