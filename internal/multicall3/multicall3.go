// Package multicall3 provides a minimal hand-rolled binding for the
// Multicall3 aggregate3Value function without requiring abigen.
package multicall3

import (
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Address is the canonical Multicall3 deployment address.
var Address = common.HexToAddress("0xcA11bde05977b3631167028862bE2a173976CA11")

// Call3Value mirrors Multicall3.Call3Value struct for ABI encoding.
type Call3Value struct {
	Target       common.Address
	AllowFailure bool
	Value        *big.Int
	CallData     []byte
}

// aggregate3ValueArgs holds the ABI arguments for aggregate3Value.
// Built once at init time using abi.Arguments directly.
var aggregate3ValueArgs abi.Arguments

func init() {
	// Build the tuple type for Call3Value: (address,bool,uint256,bytes).
	// The individual component types are constructed implicitly by abi.NewType
	// via the ArgumentMarshaling slice; only tupleTy is needed directly.
	tupleTy, _ := abi.NewType("tuple[]", "", []abi.ArgumentMarshaling{
		{Name: "target", Type: "address"},
		{Name: "allowFailure", Type: "bool"},
		{Name: "value", Type: "uint256"},
		{Name: "callData", Type: "bytes"},
	})

	aggregate3ValueArgs = abi.Arguments{
		{Name: "calls", Type: tupleTy},
	}
}

// selector is the 4-byte function selector for aggregate3Value((address,bool,uint256,bytes)[]).
var selector = func() []byte {
	sig := "aggregate3Value((address,bool,uint256,bytes)[])"
	h := crypto.Keccak256([]byte(sig))
	return h[:4]
}()

// Selector returns the 4-byte function selector for aggregate3Value.
func Selector() []byte {
	s := make([]byte, 4)
	copy(s, selector)
	return s
}

// call3ValueTuple is the Go struct used for ABI encoding — must match the
// tuple field order and types exactly.
type call3ValueTuple struct {
	Target       common.Address
	AllowFailure bool
	Value        *big.Int
	CallData     []byte
}

// EncodeAggregate3Value returns the calldata (selector + ABI-encoded args) for
// aggregate3Value((address,bool,uint256,bytes)[]).
func EncodeAggregate3Value(calls []Call3Value) ([]byte, error) {
	tuples := make([]call3ValueTuple, len(calls))
	for i, c := range calls {
		v := c.Value
		if v == nil {
			v = new(big.Int)
		}
		cd := c.CallData
		if cd == nil {
			cd = []byte{}
		}
		tuples[i] = call3ValueTuple{
			Target:       c.Target,
			AllowFailure: c.AllowFailure,
			Value:        v,
			CallData:     cd,
		}
	}

	encoded, err := aggregate3ValueArgs.Pack(tuples)
	if err != nil {
		return nil, err
	}

	calldata := make([]byte, 4+len(encoded))
	copy(calldata[:4], selector)
	copy(calldata[4:], encoded)
	return calldata, nil
}
