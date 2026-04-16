package multirunner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danal/evm-hive/internal/config"
)

// TestWiringPhasesExact asserts that WiringPhases returns exactly the expected list.
func TestWiringPhasesExact(t *testing.T) {
	expected := []string{
		"validate multi config",
		"load private keys",
		"dial sender RPC",
		"chain ID",
		"probe 1559",
		"init nonce trackers",
		"build tx builders",
		"build governors",
		"build metrics",
		"start progress reporter",
		"start sender loops",
		"watcher + wait for stop",
		"drain",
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

// TestRun_RejectsMissingMulti verifies that Run errors when cfg.TxModes.Multi is nil.
func TestRun_RejectsMissingMulti(t *testing.T) {
	cfg := &config.Config{}
	err := Run(context.Background(), cfg, nil)
	if err == nil {
		t.Fatal("expected error for nil txModes.multi, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.multi") {
		t.Errorf("error should mention txModes.multi: %v", err)
	}
}

// TestRun_RejectsInsufficientKeys verifies that Run errors when the key file has
// fewer keys than keyCount.
func TestRun_RejectsInsufficientKeys(t *testing.T) {
	// Write a temp key file with only 2 keys.
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "privatekey")
	twoKeys := strings.Join([]string{
		"ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80",
		"59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d",
	}, "\n") + "\n"
	if err := os.WriteFile(keyPath, []byte(twoKeys), 0600); err != nil {
		t.Fatalf("write key file: %v", err)
	}

	cfg := &config.Config{
		TxModes: config.TxModesConfig{
			Multi: &config.MultiTxConfig{
				Kind:     "eth_transfer",
				KeyCount: 5,
				Params: map[string]any{
					"to":          "0x951001393885fEbdE285C84C0d33616D5cEC8b3b",
					"nativeValue": "0",
				},
				RateMode: config.RateModeConfig{
					Kind:  "count",
					Count: 10,
				},
			},
		},
	}

	err := run(context.Background(), cfg, dir, nil)
	if err == nil {
		t.Fatal("expected error for insufficient keys, got nil")
	}
	if !strings.Contains(err.Error(), "5") {
		t.Errorf("error should mention required count 5: %v", err)
	}
	if !strings.Contains(err.Error(), "2") {
		t.Errorf("error should mention available count 2: %v", err)
	}
}
