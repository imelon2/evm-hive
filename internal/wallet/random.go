package wallet

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/crypto"
)

const maxRandomWallets = 100_000

// GenerateRandom returns N freshly generated wallets using crypto/rand via
// go-ethereum's crypto.GenerateKey (which reads from crypto/rand).
// Use this for the gw subcommand; it is NOT a replacement for the HD
// Generate function, which is for deterministic, reproducible pools.
func GenerateRandom(n int) ([]*Wallet, error) {
	if n <= 0 {
		return nil, fmt.Errorf("wallet: n must be > 0, got %d", n)
	}
	if n > maxRandomWallets {
		return nil, fmt.Errorf("wallet: n must be <= %d, got %d", maxRandomWallets, n)
	}
	wallets := make([]*Wallet, n)
	for i := 0; i < n; i++ {
		priv, err := crypto.GenerateKey()
		if err != nil {
			return nil, fmt.Errorf("wallet: generate key at index %d: %w", i, err)
		}
		wallets[i] = NewFromPrivateKey(priv)
	}
	return wallets, nil
}

// WritePool appends each wallet's checksummed address (one per line) to
// addrPath and its 0x-hex private key to keyPath. If overwrite is true,
// the files are truncated first; otherwise data is appended. Files are
// created with 0o600 permissions if they don't exist.
func WritePool(addrPath, keyPath string, pool []*Wallet, overwrite bool) error {
	flag := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flag |= os.O_TRUNC
	} else {
		flag |= os.O_APPEND
	}

	af, err := os.OpenFile(addrPath, flag, 0o600)
	if err != nil {
		return fmt.Errorf("wallet: open address file: %w", err)
	}
	defer af.Close()

	kf, err := os.OpenFile(keyPath, flag, 0o600)
	if err != nil {
		return fmt.Errorf("wallet: open key file: %w", err)
	}
	defer kf.Close()

	var addrBuf, keyBuf strings.Builder
	for _, w := range pool {
		addrBuf.WriteString(w.Address().Hex())
		addrBuf.WriteByte('\n')
		keyBuf.WriteString("0x")
		keyBuf.WriteString(hex.EncodeToString(crypto.FromECDSA(w.PrivateKey())))
		keyBuf.WriteByte('\n')
	}

	if _, err := af.WriteString(addrBuf.String()); err != nil {
		return fmt.Errorf("wallet: write address file: %w", err)
	}
	if _, err := kf.WriteString(keyBuf.String()); err != nil {
		return fmt.Errorf("wallet: write key file: %w", err)
	}
	return nil
}
