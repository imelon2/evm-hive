package wallet

import "github.com/ethereum/go-ethereum/common"

// NewFromAddress returns a Wallet with the given address and no private key /
// nonce tracker. Useful for recipients in operations like `sponsor` where only
// the address is needed. Calling PrivateKey() or NonceTracker() on such a
// wallet returns nil; callers must handle that (funding only reads Address()).
func NewFromAddress(addr common.Address) *Wallet {
	return &Wallet{address: addr}
}
