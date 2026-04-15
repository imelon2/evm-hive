package multicall3

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// TestSelectorMatchesKnown asserts that Selector() equals the keccak256 prefix
// of "aggregate3Value((address,bool,uint256,bytes)[])".
func TestSelectorMatchesKnown(t *testing.T) {
	sig := "aggregate3Value((address,bool,uint256,bytes)[])"
	h := crypto.Keccak256([]byte(sig))
	want := h[:4]
	got := Selector()
	if !bytes.Equal(got, want) {
		t.Fatalf("selector mismatch: got %x, want %x", got, want)
	}
}

// TestEncodeRoundTrip encodes a known small tuple and decodes it back,
// asserting equality.
func TestEncodeRoundTrip(t *testing.T) {
	target := common.HexToAddress("0x000000000000000000000000000000000000dEaD")
	val := big.NewInt(1_000_000)
	data := []byte{0xde, 0xad, 0xbe, 0xef}

	calls := []Call3Value{
		{Target: target, AllowFailure: true, Value: val, CallData: data},
		{Target: common.Address{}, AllowFailure: false, Value: big.NewInt(0), CallData: nil},
	}

	calldata, err := EncodeAggregate3Value(calls)
	if err != nil {
		t.Fatalf("EncodeAggregate3Value: %v", err)
	}

	// Verify selector prefix.
	if !bytes.Equal(calldata[:4], Selector()) {
		t.Fatalf("calldata does not start with selector")
	}

	// Decode the payload (skip the 4-byte selector).
	decoded, err := aggregate3ValueArgs.Unpack(calldata[4:])
	if err != nil {
		t.Fatalf("Unpack: %v", err)
	}
	if len(decoded) != 1 {
		t.Fatalf("expected 1 decoded arg, got %d", len(decoded))
	}

	// The unpacked value is a slice of structs; use reflect-free type assertion
	// via the concrete anonymous struct that go-ethereum ABI returns.
	raw := decoded[0]
	// go-ethereum returns []struct{...} as an interface{}; use a slice of the
	// struct mapped by field position via the tuple definition.
	// We cast to []struct with matching layout using the generated type.
	tuples, ok := raw.([]struct {
		Target       common.Address `json:"target"`
		AllowFailure bool           `json:"allowFailure"`
		Value        *big.Int       `json:"value"`
		CallData     []byte         `json:"callData"`
	})
	if !ok {
		t.Fatalf("unexpected decoded type: %T", raw)
	}

	if len(tuples) != len(calls) {
		t.Fatalf("decoded %d tuples, want %d", len(tuples), len(calls))
	}

	// First tuple.
	if tuples[0].Target != target {
		t.Errorf("tuple[0].Target: got %s, want %s", tuples[0].Target.Hex(), target.Hex())
	}
	if !tuples[0].AllowFailure {
		t.Errorf("tuple[0].AllowFailure: got false, want true")
	}
	if tuples[0].Value.Cmp(val) != 0 {
		t.Errorf("tuple[0].Value: got %s, want %s", tuples[0].Value, val)
	}
	if !bytes.Equal(tuples[0].CallData, data) {
		t.Errorf("tuple[0].CallData: got %x, want %x", tuples[0].CallData, data)
	}

	// Second tuple — nil CallData should round-trip as empty slice.
	if tuples[1].AllowFailure {
		t.Errorf("tuple[1].AllowFailure: got true, want false")
	}
	if tuples[1].Value.Sign() != 0 {
		t.Errorf("tuple[1].Value: got %s, want 0", tuples[1].Value)
	}
}
