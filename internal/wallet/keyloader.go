package wallet

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// LoadPrivateKeysFromFile reads private keys from path (one hex key per line).
// Lines that are blank or start with '#' (after trimming leading whitespace) are
// skipped. Each valid line has an optional "0x"/"0X" prefix stripped before
// calling crypto.HexToECDSA.
//
// If n > 0, only the top n keys are returned. If the file has fewer than n usable
// keys, an error is returned. If the file has strictly more than n keys, a warning
// is logged.
//
// If n <= 0, all keys from the file are returned.
//
// Duplicate addresses within the selected set are rejected with an error listing
// all offending addresses.
func LoadPrivateKeysFromFile(path string, n int) ([]*Wallet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("wallet: open %q: %w", path, err)
	}
	defer f.Close()

	var wallets []*Wallet
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		hex := strings.TrimPrefix(strings.TrimPrefix(trimmed, "0x"), "0X")
		priv, err := crypto.HexToECDSA(hex)
		if err != nil {
			return nil, fmt.Errorf("wallet: parse key in %q: %w", path, err)
		}
		wallets = append(wallets, NewFromPrivateKey(priv))
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("wallet: scan %q: %w", path, err)
	}

	total := len(wallets)

	if n > 0 {
		if total < n {
			return nil, fmt.Errorf("multi: need %d keys but %s has %d", n, path, total)
		}
		if total > n {
			log.Printf("wallet: %s has %d keys; using top %d", path, total, n)
		}
		wallets = wallets[:n]
	}

	// Detect duplicate addresses.
	seen := make(map[common.Address]int, len(wallets))
	var dups []common.Address
	for i, w := range wallets {
		addr := w.Address()
		if j, ok := seen[addr]; ok {
			if j >= 0 {
				dups = append(dups, addr)
				seen[addr] = -1 // mark as already reported
			}
		} else {
			seen[addr] = i
		}
	}
	if len(dups) > 0 {
		addrs := make([]string, len(dups))
		for i, a := range dups {
			addrs[i] = a.Hex()
		}
		return nil, fmt.Errorf("wallet: duplicate addresses in %q: %s", path, strings.Join(addrs, ", "))
	}

	return wallets, nil
}
