package singlerunner

import (
	"context"
	"testing"

	"github.com/danal/evm-hive/internal/config"
)

// TestWiringPhasesExact asserts that WiringPhases returns exactly the 16-string list.
func TestWiringPhasesExact(t *testing.T) {
	expected := []string{
		"validate single config",
		"resolve master key",
		"dial sender RPC",
		"chain ID",
		"probe 1559",
		"build single wallet",
		"init nonce tracker",
		"build tx builder",
		"build governor",
		"determine skipHeadRefresh",
		"build metrics",
		"start sender loop",
		"start progress reporter",
		"start watcher goroutine",
		"wait for stop",
		"drain senders",
		"print summary",
	}

	got := WiringPhases()
	if len(got) != len(expected) {
		t.Fatalf("WiringPhases() returned %d phases, want %d\ngot: %v", len(got), len(expected), got)
	}
	for i, want := range expected {
		if got[i] != want {
			t.Errorf("phase[%d]: got %q, want %q", i, got[i], want)
		}
	}
}

// TestRun_RejectsMissingSingle verifies that Run errors immediately when
// cfg.TxModes.Single is nil.
func TestRun_RejectsMissingSingle(t *testing.T) {
	cfg := &config.Config{}
	// TxModes.Single is nil by default
	err := Run(context.Background(), cfg, nil)
	if err == nil {
		t.Fatal("expected error for nil txModes.single, got nil")
	}
}

// TestRun_RejectsMissingMasterKey verifies that Run errors when single.masterKey
// is empty.
func TestRun_RejectsMissingMasterKey(t *testing.T) {
	cfg := &config.Config{
		TxModes: config.TxModesConfig{
			Single: &config.SingleTxConfig{
				Kind:      "eth_transfer",
				MasterKey: "", // empty
			},
		},
	}
	err := Run(context.Background(), cfg, nil)
	if err == nil {
		t.Fatal("expected error for empty masterKey, got nil")
	}
}
