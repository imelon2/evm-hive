// Package sender implements 1559-capability probing and unsigned transaction
// builders for the evm-hive stress generator.
package sender

import (
	"context"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum"
)

const (
	// TxTypeEIP1559 selects EIP-1559 dynamic-fee transactions.
	TxTypeEIP1559 = "eip1559"
	// TxTypeLegacy selects legacy (pre-1559) transactions.
	TxTypeLegacy = "legacy"
)

// FeeHistoryClient is the minimal interface needed by Probe1559.
// ethclient.Client satisfies this interface.
type FeeHistoryClient interface {
	FeeHistory(ctx context.Context, blockCount uint64, lastBlock *big.Int, rewardPercentiles []float64) (*ethereum.FeeHistory, error)
}

// downgradeMarkers are error message substrings (lower-cased) that indicate the
// node does not support eth_feeHistory and we should fall back to legacy txs.
// Only exact protocol-level markers are listed; generic strings like "not supported"
// are intentionally excluded to avoid false positives on infrastructure errors.
var downgradeMarkers = []string{
	"transaction type not supported",
	"invalid transaction type",
	"method eth_feehistory does not exist",
	"method not found",
}

// transportMarkers are error message substrings (lower-cased) that indicate a
// network / transport problem rather than a missing RPC method.  These MUST NOT
// trigger a downgrade to legacy transactions because the node may well support
// 1559 but was momentarily unreachable.
var transportMarkers = []string{
	"connection refused",
	"eof",
	"i/o timeout",
	"context deadline exceeded",
	"context canceled",
	"502",
	"503",
	"504",
	"500",
	"bad gateway",
	"service unavailable",
	"gateway timeout",
	"internal server error",
}

// Probe1559 determines the transaction type to use for a run.
//
//   - On success (FeeHistory returns no error): ("eip1559", "feeHistory ok", nil).
//   - On a "method not found" class error (see downgradeMarkers): ("legacy", reason, nil).
//   - On any transport / infrastructure error (see transportMarkers): ("", "", err).
//   - On any other unrecognised error: ("", "", err).
//
// The transport-error deny-list takes precedence: if an error matches both a
// downgrade marker and a transport marker it is returned as an error (no
// downgrade).
func Probe1559(ctx context.Context, client FeeHistoryClient) (txType string, reason string, err error) {
	_, probeErr := client.FeeHistory(ctx, 1, nil, nil)
	if probeErr == nil {
		return TxTypeEIP1559, "feeHistory ok", nil
	}

	msg := strings.ToLower(probeErr.Error())

	// Transport-error deny-list wins: bubble up without downgrade.
	for _, marker := range transportMarkers {
		if strings.Contains(msg, marker) {
			return "", "", probeErr
		}
	}

	// Allowlist: downgrade to legacy.
	for _, marker := range downgradeMarkers {
		if strings.Contains(msg, marker) {
			return TxTypeLegacy, "feeHistory unavailable: " + probeErr.Error(), nil
		}
	}

	// Unrecognised error: bubble up.
	return "", "", probeErr
}
