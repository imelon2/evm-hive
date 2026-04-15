package wallet

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestNewFromAddress(t *testing.T) {
	addr := common.HexToAddress("0xDeaD000000000000000000000000000000000000")
	w := NewFromAddress(addr)

	if w.Address() != addr {
		t.Errorf("address round-trip: got %s, want %s", w.Address().Hex(), addr.Hex())
	}
	if w.PrivateKey() != nil {
		t.Error("expected PrivateKey() == nil for address-only wallet")
	}
	if w.NonceTracker() != nil {
		t.Error("expected NonceTracker() == nil for address-only wallet")
	}
}
