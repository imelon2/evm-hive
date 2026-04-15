package sender

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum"
)

// fakeHistoryClient is a test double for FeeHistoryClient.
type fakeHistoryClient struct {
	err error
}

func (f *fakeHistoryClient) FeeHistory(_ context.Context, _ uint64, _ *big.Int, _ []float64) (*ethereum.FeeHistory, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &ethereum.FeeHistory{OldestBlock: big.NewInt(1)}, nil
}

func TestProbeSuccessReturns1559(t *testing.T) {
	txType, reason, err := Probe1559(context.Background(), &fakeHistoryClient{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if txType != TxTypeEIP1559 {
		t.Errorf("txType = %q, want %q", txType, TxTypeEIP1559)
	}
	if reason != "feeHistory ok" {
		t.Errorf("reason = %q, want %q", reason, "feeHistory ok")
	}
}

func TestProbeMethodNotFoundDowngrades(t *testing.T) {
	errMsg := "the method eth_feeHistory does not exist/is not available"
	txType, reason, err := Probe1559(context.Background(), &fakeHistoryClient{err: errors.New(errMsg)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if txType != TxTypeLegacy {
		t.Errorf("txType = %q, want %q", txType, TxTypeLegacy)
	}
	if !strings.Contains(reason, "feeHistory unavailable") {
		t.Errorf("reason %q does not contain expected snippet", reason)
	}
}

func TestProbeTransportErrorBubblesUp(t *testing.T) {
	origErr := errors.New("context deadline exceeded")
	txType, reason, err := Probe1559(context.Background(), &fakeHistoryClient{err: origErr})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, origErr) {
		t.Errorf("err = %v, want %v", err, origErr)
	}
	if txType != "" || reason != "" {
		t.Errorf("txType=%q reason=%q, both should be empty on transport error", txType, reason)
	}
}

func TestProbeHTTP5xxBubblesUp(t *testing.T) {
	origErr := errors.New("502 Bad Gateway")
	txType, _, err := Probe1559(context.Background(), &fakeHistoryClient{err: origErr})
	if err == nil {
		t.Fatal("expected error to bubble up, got nil")
	}
	if txType != "" {
		t.Errorf("txType = %q, want empty on transport error", txType)
	}
}

func TestProbeTxTypeNotSupportedDowngrades(t *testing.T) {
	origErr := errors.New("transaction type not supported")
	txType, reason, err := Probe1559(context.Background(), &fakeHistoryClient{err: origErr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if txType != TxTypeLegacy {
		t.Errorf("txType = %q, want %q", txType, TxTypeLegacy)
	}
	if reason == "" {
		t.Error("expected non-empty reason")
	}
}

func TestProbeAllowlistAndDenylistTable(t *testing.T) {
	tests := []struct {
		name      string
		errMsg    string
		wantType  string // "" means error expected
		wantError bool
	}{
		// Allowlist markers → downgrade
		{"method not found", "method not found", TxTypeLegacy, false},
		{"invalid transaction type", "invalid transaction type", TxTypeLegacy, false},
		{"eth_feehistory does not exist", "method eth_feehistory does not exist", TxTypeLegacy, false},
		{"transaction type not supported", "transaction type not supported", TxTypeLegacy, false},
		// Mixed case → downgrade (case-insensitive)
		{"Method Not Found upper", "Method Not Found", TxTypeLegacy, false},
		// Removed broad markers must now bubble up as errors
		{"not supported generic", "not supported", "", true},
		{"unsupported method", "unsupported method", "", true},
		{"invalid method", "invalid method", "", true},
		// Transport errors → bubble up
		{"connection refused", "dial tcp: connection refused", "", true},
		{"eof", "read tcp: EOF", "", true},
		{"i/o timeout", "read tcp: i/o timeout", "", true},
		{"context canceled", "context canceled", "", true},
		{"503", "503 Service Unavailable", "", true},
		{"504", "504 Gateway Timeout", "", true},
		// Unrecognised error → bubble up
		{"unrecognised", "some weird rpc error we don't know about", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			txType, _, err := Probe1559(context.Background(), &fakeHistoryClient{err: errors.New(tt.errMsg)})
			if tt.wantError {
				if err == nil {
					t.Errorf("expected error, got txType=%q", txType)
				}
				if txType != "" {
					t.Errorf("txType = %q, want empty on error", txType)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if txType != tt.wantType {
					t.Errorf("txType = %q, want %q", txType, tt.wantType)
				}
			}
		})
	}
}

// TestProbeDoesNotDowngradeOnGenericNotSupported ensures that a generic
// "feature not supported for this network" error is NOT treated as a
// downgrade-to-legacy signal — it should bubble up as an error instead.
func TestProbeDoesNotDowngradeOnGenericNotSupported(t *testing.T) {
	origErr := errors.New("feature not supported for this network")
	txType, reason, err := Probe1559(context.Background(), &fakeHistoryClient{err: origErr})
	if err == nil {
		t.Fatalf("expected error to bubble up, got txType=%q reason=%q", txType, reason)
	}
	if txType != "" {
		t.Errorf("txType = %q, want empty (must not downgrade on generic not-supported)", txType)
	}
}
