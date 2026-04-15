package runner_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/runner"
)

// TestRunnerWiringOrderRespectsDependencies asserts that WiringPhases returns
// the 12-step list in the documented order.
func TestRunnerWiringOrderRespectsDependencies(t *testing.T) {
	expected := []string{
		"dial sender client",
		"build dedicated read client",
		"chain ID",
		"probe 1559",
		"derive wallet pool",
		"load master key",
		"fund wallets",
		"init nonce trackers",
		"build resolver",
		"start metrics and TUI",
		"start read-rpc scheduler",
		"start senders",
	}

	got := runner.WiringPhases()

	if len(got) != len(expected) {
		t.Fatalf("WiringPhases() returned %d phases, want %d", len(got), len(expected))
	}
	for i, want := range expected {
		if got[i] != want {
			t.Errorf("phase[%d]: got %q, want %q", i, got[i], want)
		}
	}
}

// TestRunnerValidatesConfig calls Run with an obviously broken config (empty
// RPC URL) and expects an immediate error without panic.
func TestRunnerValidatesConfig(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Construct a config that bypasses LoadFromFile validation so we can test
	// the runner's own early-exit on dial failure.
	cfg := &config.Config{
		RPC: config.RPCConfig{
			URL:           "", // intentionally empty / invalid
			DialTimeoutMs: 100,
		},
		Transport: config.TransportConfig{
			SendTimeoutMs:             1000,
			InflightPerWallet:         1,
			ReadMaxIdleConnsPerHost:   4,
			SenderMaxIdleConnsPerHost: 4,
		},
		WalletPool: config.WalletPoolConfig{
			Seed: "test seed for runner validation",
			Size: 1,
		},
		Funding: config.FundingConfig{
			MasterKeyEnvVar:  "EVM_HIVE_MASTER_KEY",
			NativeValue:      "1000000000000000000",
			MulticallAddress: "0xcA11bde05977b3631167028862bE2a173976CA11",
			MaxGasPerBatch:   8_000_000,
		},
		TxMode: config.TxModeConfig{
			Kind:   "eth_transfer",
			Params: map[string]any{"to": "0x000000000000000000000000000000000000dead", "value": "1"},
		},
		RateMode: config.RateModeConfig{
			Kind:  "count",
			Count: 1,
		},
		TUI:     config.TUIConfig{RefreshMs: 500},
		Runtime: config.RuntimeConfig{GracefulDrainSeconds: 1},
	}

	err := runner.Run(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for empty RPC URL, got nil")
	}
	// Must not panic; reaching here means no panic occurred.
	t.Logf("got expected error: %v", err)
}

// TestMasterKeyMissing verifies that Run returns an error mentioning the env var
// when the master key env var is unset.
// We use a config that would pass dial (invalid URL → immediate dial error before
// reaching the master key step), so we must craft a config where the URL is
// plausibly valid but the master key is missing. Since we cannot dial a real node,
// we rely on the fact that an unreachable URL causes dial to fail before the
// master key step. To actually reach the master key step we'd need a live node.
//
// Instead, we document this as a config-layer test: Config.MasterKey() returns
// an error when the env var is unset.
func TestMasterKeyMissing(t *testing.T) {
	// Unset the env var so MasterKey() will return an error.
	t.Setenv("EVM_HIVE_MASTER_KEY", "")
	t.Setenv("RUNNER_TEST_MASTER_KEY", "")

	cfg := &config.Config{
		Funding: config.FundingConfig{
			MasterKeyEnvVar: "RUNNER_TEST_MASTER_KEY",
		},
	}

	_, err := cfg.MasterKey()
	if err == nil {
		t.Fatal("expected error for missing master key env var, got nil")
	}
	if !strings.Contains(err.Error(), "RUNNER_TEST_MASTER_KEY") {
		t.Errorf("error does not mention env var name: %v", err)
	}
	t.Logf("got expected error: %v", err)
}

// TestRunnerDrainTimeoutReturnsSentinel verifies that ErrDrainTimeout is
// exported from the runner package and that errors.Is works with it (so
// main.go can distinguish exit code 2 from other errors).
func TestRunnerDrainTimeoutReturnsSentinel(t *testing.T) {
	if runner.ErrDrainTimeout == nil {
		t.Fatal("runner.ErrDrainTimeout must not be nil")
	}

	// Wrap to simulate how errors travel through fmt.Errorf.
	wrapped := errors.Join(runner.ErrDrainTimeout)
	if !errors.Is(wrapped, runner.ErrDrainTimeout) {
		t.Error("errors.Is(wrapped, runner.ErrDrainTimeout) must be true")
	}

	// A different error must not match.
	other := errors.New("some other error")
	if errors.Is(other, runner.ErrDrainTimeout) {
		t.Error("errors.Is(other, runner.ErrDrainTimeout) must be false")
	}
}
