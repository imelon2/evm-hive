package sender

import (
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
)

func TestChainStateBeforeFetch(t *testing.T) {
	cs := NewChainState()
	if cs.Head() != nil {
		t.Errorf("Head() before fetch = %v, want nil", cs.Head())
	}
	if cs.GasTipCap() != nil {
		t.Errorf("GasTipCap() before fetch = %v, want nil", cs.GasTipCap())
	}
	if cs.GasPrice() != nil {
		t.Errorf("GasPrice() before fetch = %v, want nil", cs.GasPrice())
	}
	if cs.LastFetchAge() != 0 {
		t.Errorf("LastFetchAge() before fetch = %v, want 0", cs.LastFetchAge())
	}
}

func TestChainStateAfterFetch(t *testing.T) {
	cs := NewChainState()
	h := &types.Header{Number: big.NewInt(42)}
	cs.head.Store(h)
	tip := big.NewInt(1_000_000_000)
	cs.gasTipCap.Store(tip)
	gp := big.NewInt(2_000_000_000)
	cs.gasPrice.Store(gp)
	cs.markFetched()

	if got := cs.Head(); got == nil || got.Number.Int64() != 42 {
		t.Errorf("Head() = %v, want header with Number=42", got)
	}
	if got := cs.GasTipCap(); got == nil || got.Cmp(tip) != 0 {
		t.Errorf("GasTipCap() = %v, want %v", got, tip)
	}
	if got := cs.GasPrice(); got == nil || got.Cmp(gp) != 0 {
		t.Errorf("GasPrice() = %v, want %v", got, gp)
	}
	if age := cs.LastFetchAge(); age <= 0 || age > time.Second {
		t.Errorf("LastFetchAge() = %v, want 0 < age < 1s", age)
	}
}
