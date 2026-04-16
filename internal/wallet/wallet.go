// Package wallet provides a BIP-32 HD wallet pool at derivation path
// m/44'/60'/0'/0/{i} with per-wallet nonce tracking.
//
// Seed resolution for Generate:
//   - If seed is a valid BIP-39 mnemonic, it is used directly.
//   - Otherwise, if seed (after stripping optional "0x" prefix) decodes to
//     exactly 16, 20, 24, 28, or 32 hex bytes, those bytes are used as
//     BIP-39 entropy to derive a mnemonic.
//   - Otherwise, SHA-256(seed) produces 32 bytes of entropy which are used
//     to derive a mnemonic.
package wallet

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	hdwallet "github.com/miguelmota/go-ethereum-hdwallet"
	"github.com/tyler-smith/go-bip39"
)

// Wallet holds a derived Ethereum account together with its nonce tracker.
type Wallet struct {
	address    common.Address
	privateKey *ecdsa.PrivateKey
	nonce      *NonceTracker
}

// Address returns the Ethereum address of the wallet.
func (w *Wallet) Address() common.Address {
	return w.address
}

// PrivateKey returns the ECDSA private key for the wallet.
func (w *Wallet) PrivateKey() *ecdsa.PrivateKey {
	return w.privateKey
}

// NonceTracker returns the nonce tracker associated with this wallet, or nil
// if the wallet was created without one (e.g. via NewFromAddress).
func (w *Wallet) NonceTracker() *NonceTracker {
	return w.nonce
}

// NonceTracker is a monotonically incrementing nonce counter.
// Call Init once (after funding confirms) to seed the counter from the chain.
type NonceTracker struct {
	mu      sync.Mutex
	current uint64
	// initVal is the value stored by the most recent Init call.
	// Rollback will not decrement below this floor.
	initVal uint64
	// seeded tracks whether Init has been called at least once.
	seeded atomic.Bool
}

// Init fetches the pending nonce for addr from client and seeds the tracker.
// It is idempotent: calling it a second time re-fetches and overwrites.
func (n *NonceTracker) Init(ctx context.Context, client interface {
	PendingNonceAt(ctx context.Context, account common.Address) (uint64, error)
}, addr common.Address) error {
	nonce, err := client.PendingNonceAt(ctx, addr)
	if err != nil {
		return fmt.Errorf("wallet: fetch nonce for %s: %w", addr.Hex(), err)
	}
	n.mu.Lock()
	n.current = nonce
	n.initVal = nonce
	n.mu.Unlock()
	n.seeded.Store(true)
	return nil
}

// InitConfirmed fetches the confirmed (latest-block) nonce for addr instead of
// the pending nonce. Use this when you want to start from the last mined nonce,
// ignoring any pending transactions in the mempool.
func (n *NonceTracker) InitConfirmed(ctx context.Context, client interface {
	NonceAt(ctx context.Context, account common.Address, blockNumber *big.Int) (uint64, error)
}, addr common.Address) error {
	nonce, err := client.NonceAt(ctx, addr, nil)
	if err != nil {
		return fmt.Errorf("wallet: fetch confirmed nonce for %s: %w", addr.Hex(), err)
	}
	n.mu.Lock()
	n.current = nonce
	n.initVal = nonce
	n.mu.Unlock()
	n.seeded.Store(true)
	return nil
}

// Next returns the current nonce and atomically increments it.
func (n *NonceTracker) Next() uint64 {
	n.mu.Lock()
	v := n.current
	n.current++
	n.mu.Unlock()
	return v
}

// Current returns the current nonce without incrementing (useful for tests).
func (n *NonceTracker) Current() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.current
}

// Rollback decrements the tracker so the most-recent Next() value is reusable.
// Intended for send-failure paths where the nonce was advanced but no tx
// actually reached the mempool. Safe under mutex; no-op if tracker was never
// advanced past init.
func (n *NonceTracker) Rollback() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.current > n.initVal {
		n.current--
	}
}

// NewFromPrivateKey creates a Wallet directly from a raw ECDSA private key.
// This is primarily useful in tests that need a wallet without BIP-32
// derivation overhead.
func NewFromPrivateKey(priv *ecdsa.PrivateKey) *Wallet {
	return &Wallet{
		address:    crypto.PubkeyToAddress(priv.PublicKey),
		privateKey: priv,
		nonce:      &NonceTracker{},
	}
}

// Generate derives n wallets deterministically from seed using the BIP-44
// path m/44'/60'/0'/0/{i}.
//
// Seed resolution (see package doc for full rules).
func Generate(seed string, n int) ([]*Wallet, error) {
	if n <= 0 {
		return nil, errors.New("wallet: n must be > 0")
	}

	mnemonic, err := seedToMnemonic(seed)
	if err != nil {
		return nil, fmt.Errorf("wallet: derive mnemonic: %w", err)
	}

	hd, err := hdwallet.NewFromMnemonic(mnemonic)
	if err != nil {
		return nil, fmt.Errorf("wallet: create hd wallet: %w", err)
	}

	wallets := make([]*Wallet, n)
	for i := 0; i < n; i++ {
		path, err := hdwallet.ParseDerivationPath("m/44'/60'/0'/0/" + strconv.Itoa(i))
		if err != nil {
			return nil, fmt.Errorf("wallet: parse derivation path for index %d: %w", i, err)
		}
		account, err := hd.Derive(path, false)
		if err != nil {
			return nil, fmt.Errorf("wallet: derive account at index %d: %w", i, err)
		}
		pk, err := hd.PrivateKey(account)
		if err != nil {
			return nil, fmt.Errorf("wallet: get private key at index %d: %w", i, err)
		}
		wallets[i] = &Wallet{
			address:    account.Address,
			privateKey: pk,
			nonce:      &NonceTracker{},
		}
	}
	return wallets, nil
}

// validEntropyLengths are the byte lengths accepted by bip39.NewMnemonic.
var validEntropyLengths = map[int]bool{16: true, 20: true, 24: true, 28: true, 32: true}

// weakSeedWarnOnce guards the single-process warning for short/non-standard seeds.
var weakSeedWarnOnce sync.Once

// seedToMnemonic converts an arbitrary seed string to a BIP-39 mnemonic using
// the rules described in the package documentation.
func seedToMnemonic(seed string) (string, error) {
	// Fast path: already a valid mnemonic.
	if bip39.IsMnemonicValid(seed) {
		return seed, nil
	}

	// Try to decode as hex entropy (with or without 0x prefix).
	stripped := strings.TrimPrefix(seed, "0x")
	if b, err := hex.DecodeString(stripped); err == nil && validEntropyLengths[len(b)] {
		return bip39.NewMnemonic(b)
	}

	// Fall back: SHA-256 of the raw seed string → 32-byte entropy.
	// Warn once per process when the raw seed is shorter than 32 bytes,
	// indicating potentially weak entropy.
	if len(seed) < 32 {
		weakSeedWarnOnce.Do(func() {
			log.Printf("WARN: wallet seed is not a BIP-39 mnemonic or valid hex entropy; deriving via SHA-256. DO NOT use this pool with funded keys on any live network.")
		})
	}
	sum := sha256.Sum256([]byte(seed))
	return bip39.NewMnemonic(sum[:])
}
