package sender_test

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/sender"
	"github.com/danal/evm-hive/internal/wallet"
)

func TestEthBuilder_TxTypeOverrideLegacy(t *testing.T) {
	priv, _ := crypto.GenerateKey()
	w := wallet.NewFromPrivateKey(priv)

	b, err := sender.NewBuilder(config.TxModeConfig{
		Kind: "eth_transfer",
		Params: map[string]any{
			"to":          "0x4337E2176caca2eead8Da81046eB7be30B12BA3a",
			"nativeValue": "1000",
			"txType":      "legacy",
			"gasPrice":    "1000000000",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	tx, err := b.Build(context.Background(), w, sender.BuildContext{
		ChainID: big.NewInt(1),
		TxType:  sender.TxTypeEIP1559, // probe says 1559, but override must flip to legacy
		Head:    &types.Header{BaseFee: big.NewInt(1e9)},
	})
	if err != nil {
		t.Fatal(err)
	}

	if tx.Type() != types.LegacyTxType {
		t.Fatalf("expected LegacyTxType (%d), got type=%d", types.LegacyTxType, tx.Type())
	}

	_ = common.Address{} // keep import
}
