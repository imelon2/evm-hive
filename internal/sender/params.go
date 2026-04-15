package sender

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

// getString retrieves a string value from params map by key.
// Returns an error if the key is missing or the value is not a string.
func getString(params map[string]any, key string) (string, error) {
	v, ok := params[key]
	if !ok {
		return "", fmt.Errorf("sender: params.%s: required key missing", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("sender: params.%s: expected string, got %T", key, v)
	}
	return s, nil
}

// getBigIntDecimal retrieves a decimal big.Int from params map by key.
// If the key is absent, dflt is returned (which may be nil).
// Returns an error if the value is present but cannot be parsed as a decimal integer.
func getBigIntDecimal(params map[string]any, key string, dflt *big.Int) (*big.Int, error) {
	v, ok := params[key]
	if !ok {
		return dflt, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("sender: params.%s: expected string, got %T", key, v)
	}
	n := new(big.Int)
	if _, ok := n.SetString(s, 10); !ok {
		return nil, fmt.Errorf("sender: params.%s: invalid decimal integer %q", key, s)
	}
	return n, nil
}

// getBigIntDecimalAny returns the decimal value of the first matching alias key,
// or dflt if none of the keys are present.  If a key is present but its value
// cannot be parsed as a decimal integer, an error is returned naming all tried keys.
// Useful for user-facing aliases like nativeValue ↔ value.
func getBigIntDecimalAny(params map[string]any, keys []string, dflt *big.Int) (*big.Int, error) {
	for _, key := range keys {
		v, ok := params[key]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("sender: params.%s: expected string, got %T (tried keys: %s)", key, v, strings.Join(keys, ", "))
		}
		n := new(big.Int)
		if _, ok2 := n.SetString(s, 10); !ok2 {
			return nil, fmt.Errorf("sender: params.%s: invalid decimal integer %q (tried keys: %s)", key, s, strings.Join(keys, ", "))
		}
		return n, nil
	}
	return dflt, nil
}

// getHexBytes retrieves a 0x-prefixed hex byte slice from params map by key.
// Returns an error if the key is missing or the value cannot be decoded.
func getHexBytes(params map[string]any, key string) ([]byte, error) {
	s, err := getString(params, key)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimPrefix(s, "0x")
	trimmed = strings.TrimPrefix(trimmed, "0X")
	b, err := hex.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("sender: params.%s: invalid hex %q: %w", key, s, err)
	}
	return b, nil
}

// getAddress retrieves a hex Ethereum address from params map by key.
// Returns an error if the key is missing or not a valid hex address.
func getAddress(params map[string]any, key string) (common.Address, error) {
	s, err := getString(params, key)
	if err != nil {
		return common.Address{}, err
	}
	if !common.IsHexAddress(s) {
		return common.Address{}, fmt.Errorf("sender: params.%s: invalid hex address %q", key, s)
	}
	return common.HexToAddress(s), nil
}
