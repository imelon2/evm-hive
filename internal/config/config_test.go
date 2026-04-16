package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeYAML writes content to a temp file and returns the path.
func writeYAML(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("writeYAML: %v", err)
	}
	return path
}

// minimalBase is a minimal valid YAML for the full LoadFromFile validator.
// NOTE: LoadFromFile now only validates transport/rpc/funding/readRpc/walletPool.
// The old txMode/rateMode top-level fields are gone.
const minimalBase = `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
sponsor:
  nativeValue: "1000000000000000000"
`

func TestDefaultsApplied(t *testing.T) {
	path := writeYAML(t, minimalBase)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	checks := []struct {
		name string
		got  int
		want int
	}{
		{"rpc.dialTimeoutMs", cfg.RPC.DialTimeoutMs, 10000},
		{"transport.sendTimeoutMs", cfg.Transport.SendTimeoutMs, 10000},
		{"transport.inflightPerWallet", cfg.Transport.InflightPerWallet, 1},
		{"transport.readMaxIdleConnsPerHost", cfg.Transport.ReadMaxIdleConnsPerHost, 32},
		{"transport.senderMaxIdleConnsPerHost", cfg.Transport.SenderMaxIdleConnsPerHost, 256},
		{"tui.refreshMs", cfg.TUI.RefreshMs, 500},
		{"runtime.gracefulDrainSeconds", cfg.Runtime.GracefulDrainSeconds, 5},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, c.got, c.want)
		}
	}
	if cfg.Funding.MasterKeyEnvVar != "EVM_HIVE_MASTER_KEY" {
		t.Errorf("funding.masterKeyEnvVar: got %q, want %q", cfg.Funding.MasterKeyEnvVar, "EVM_HIVE_MASTER_KEY")
	}
	if cfg.Funding.MulticallAddress != "0xcA11bde05977b3631167028862bE2a173976CA11" {
		t.Errorf("funding.multicallAddress: got %q, want default", cfg.Funding.MulticallAddress)
	}
	if cfg.Funding.MaxGasPerBatch != 8_000_000 {
		t.Errorf("funding.maxGasPerBatch: got %d, want 8000000", cfg.Funding.MaxGasPerBatch)
	}
}

func TestRejectSizeOutOfRange(t *testing.T) {
	tests := []struct {
		name    string
		size    string
		wantErr bool
	}{
		{"size=0", "0", true},
		{"size=2001", "2001", true},
		{"size=2000", "2000", false},
		{"size=1", "1", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			y := strings.ReplaceAll(minimalBase, "size: 10", "size: "+tc.size)
			path := writeYAML(t, y)
			_, err := LoadFromFile(path)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for size=%s, got nil", tc.size)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for size=%s: %v", tc.size, err)
			}
		})
	}
}

func TestMaxGasPerBatchMustBeAboveBaseTxCost(t *testing.T) {
	tests := []struct {
		name    string
		maxGas  string
		wantErr bool
	}{
		{"20000 -> error", "20000", true},
		{"21000 -> error", "21000", true},
		{"25000 -> ok", "25000", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			base := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
sponsor:
  nativeValue: "1000000000000000000"
  maxGasPerBatch: ` + tc.maxGas + `
`
			path := writeYAML(t, base)
			_, err := LoadFromFile(path)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for maxGasPerBatch=%s, got nil", tc.maxGas)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for maxGasPerBatch=%s: %v", tc.maxGas, err)
			}
		})
	}
}

func TestEnvOverrideSeed(t *testing.T) {
	full := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
  seed: "original seed"
sponsor:
  nativeValue: "1000000000000000000"
`
	t.Setenv("EVM_HIVE_SEED", "env override seed")
	path := writeYAML(t, full)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.WalletPool.Seed != "env override seed" {
		t.Errorf("expected seed from env, got %q", cfg.WalletPool.Seed)
	}
}

func TestMasterKeyRead(t *testing.T) {
	path := writeYAML(t, minimalBase)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Run("env set wins over yaml", func(t *testing.T) {
		cfg2 := *cfg
		cfg2.Funding.MasterKey = "yaml-key-value"
		t.Setenv("EVM_HIVE_MASTER_KEY", "0xdeadbeef")
		key, err := cfg2.MasterKey()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if key != "0xdeadbeef" {
			t.Errorf("got %q, want env value %q", key, "0xdeadbeef")
		}
	})

	t.Run("env unset yaml set returns yaml value", func(t *testing.T) {
		cfg2 := *cfg
		cfg2.Funding.MasterKey = "yaml-key-value"
		os.Unsetenv("EVM_HIVE_MASTER_KEY")
		key, err := cfg2.MasterKey()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if key != "yaml-key-value" {
			t.Errorf("got %q, want %q", key, "yaml-key-value")
		}
	})

	t.Run("both empty returns error naming both", func(t *testing.T) {
		cfg2 := *cfg
		cfg2.Funding.MasterKey = ""
		os.Unsetenv("EVM_HIVE_MASTER_KEY")
		_, err := cfg2.MasterKey()
		if err == nil {
			t.Error("expected error when both env var and yaml key are empty, got nil")
		}
		if !strings.Contains(err.Error(), "EVM_HIVE_MASTER_KEY") {
			t.Errorf("error should name the env var: %v", err)
		}
		if !strings.Contains(err.Error(), "funding.masterKey") {
			t.Errorf("error should name funding.masterKey: %v", err)
		}
	})

	t.Run("custom env var name", func(t *testing.T) {
		cfg2 := *cfg
		cfg2.Funding.MasterKeyEnvVar = "MY_CUSTOM_KEY"
		t.Setenv("MY_CUSTOM_KEY", "custom-key-value")
		key, err := cfg2.MasterKey()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if key != "custom-key-value" {
			t.Errorf("got %q, want %q", key, "custom-key-value")
		}
	})
}

func TestRejectsNonHTTPScheme(t *testing.T) {
	baseYAML := func(u string) string {
		return `
walletPool:
  size: 10
sponsor:
  nativeValue: "1000000000000000000"
rpc:
  url: "` + u + `"
`
	}

	rejectCases := []string{
		"file:///etc/shadow",
		"ftp://example.com",
		"://no-scheme",
		"",
	}
	for _, u := range rejectCases {
		t.Run("reject:"+u, func(t *testing.T) {
			path := writeYAML(t, baseYAML(u))
			_, err := LoadFromFile(path)
			if err == nil {
				t.Errorf("expected error for URL %q, got nil", u)
			}
		})
	}

	allowCases := []string{
		"http://localhost:8545",
		"https://mainnet.example.com",
		"ws://localhost:8546",
		"wss://mainnet.example.com",
	}
	for _, u := range allowCases {
		t.Run("allow:"+u, func(t *testing.T) {
			path := writeYAML(t, baseYAML(u))
			_, err := LoadFromFile(path)
			if err != nil {
				// Only fail if the error is about the scheme; other validation
				// errors (e.g. missing params) are irrelevant here.
				if strings.Contains(err.Error(), "rpc.url") {
					t.Errorf("unexpected rpc.url error for %q: %v", u, err)
				}
			}
		})
	}
}

// ─── Sponsor tests ────────────────────────────────────────────────────────────

// minimalSponsorYAML is the minimal YAML that LoadSponsorFromFile should accept.
const minimalSponsorYAML = `
rpc:
  url: "http://127.0.0.1:8545"
transport:
  sendTimeoutMs: 10000
sponsor:
  masterKey: "0x2a80cfc562233ec8b78f923f592f6fbaae78c3f3484896227bca901f09af5ad7"
  nativeValue: "10000000000000000"
  multicallAddress: "0xcA11bde05977b3631167028862bE2a173976CA11"
  maxGasPerBatch: 8000000
`

func TestValidateSponsor_AllowsMinimalYAML(t *testing.T) {
	path := writeYAML(t, minimalSponsorYAML)
	cfg, err := LoadSponsorFromFile(path)
	if err != nil {
		t.Fatalf("LoadSponsorFromFile: unexpected error: %v", err)
	}
	if cfg.Funding.NativeValue != "10000000000000000" {
		t.Errorf("sponsor.nativeValue: got %q, want %q", cfg.Funding.NativeValue, "10000000000000000")
	}
}

func TestValidateSponsor_RejectsBadRPCScheme(t *testing.T) {
	y := strings.ReplaceAll(minimalSponsorYAML, `"http://127.0.0.1:8545"`, `"file:///x"`)
	path := writeYAML(t, y)
	_, err := LoadSponsorFromFile(path)
	if err == nil {
		t.Fatal("expected error for file:// scheme, got nil")
	}
	if !strings.Contains(err.Error(), "rpc.url") {
		t.Errorf("error should mention rpc.url: %v", err)
	}
}

func TestLoadFromFile_StillRequiresStressFields(t *testing.T) {
	// A sponsor-only YAML must be rejected by the full LoadFromFile validator
	// because it lacks walletPool.size (defaults to 0 which is out of range).
	path := writeYAML(t, minimalSponsorYAML)
	_, err := LoadFromFile(path)
	if err == nil {
		t.Fatal("expected LoadFromFile to reject a sponsor-only YAML, got nil")
	}
}

// ─── Single tests ─────────────────────────────────────────────────────────────

const minimalSingleYAML = `
rpc:
  url: "http://127.0.0.1:8545"
transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
txModes:
  single:
    kind: eth_transfer
    masterKey: "0x2a80cfc562233ec8b78f923f592f6fbaae78c3f3484896227bca901f09af5ad7"
    params:
      to: "0x4337E2176caca2eead8Da81046eB7be30B12BA3a"
      nativeValue: "10000000000000000"
    rateMode:
      kind: count
      count: 10
`

func TestLoadSingle_Minimal(t *testing.T) {
	path := writeYAML(t, minimalSingleYAML)
	cfg, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("LoadSingleFromFile: unexpected error: %v", err)
	}
	if cfg.TxModes.Single == nil {
		t.Fatal("txModes.single is nil after load")
	}
	if cfg.TxModes.Single.Kind != "eth_transfer" {
		t.Errorf("kind: got %q, want %q", cfg.TxModes.Single.Kind, "eth_transfer")
	}
	if cfg.TxModes.Single.RateMode.Count != 10 {
		t.Errorf("rateMode.count: got %d, want 10", cfg.TxModes.Single.RateMode.Count)
	}
}

func TestValidateSingle_RejectsMissingSingle(t *testing.T) {
	y := `
rpc:
  url: "http://127.0.0.1:8545"
transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
`
	path := writeYAML(t, y)
	_, err := LoadSingleFromFile(path)
	if err == nil {
		t.Fatal("expected error for missing txModes.single, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.single is required") {
		t.Errorf("error should mention txModes.single is required: %v", err)
	}
}

func TestValidateSingle_RejectsUnknownKind(t *testing.T) {
	y := strings.ReplaceAll(minimalSingleYAML, "kind: eth_transfer", "kind: foo")
	path := writeYAML(t, y)
	_, err := LoadSingleFromFile(path)
	if err == nil {
		t.Fatal("expected error for unknown kind, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.single.kind") {
		t.Errorf("error should mention txModes.single.kind: %v", err)
	}
}

func TestValidateSingle_AcceptsNativeValueAlias(t *testing.T) {
	// nativeValue is the user-facing alias; should load clean
	path := writeYAML(t, minimalSingleYAML)
	_, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("expected no error for nativeValue alias, got: %v", err)
	}
}

func TestValidateSingle_AcceptsValueKey(t *testing.T) {
	// params.value is also accepted (back-compat with builder's native key)
	y := strings.ReplaceAll(minimalSingleYAML, "nativeValue: \"10000000000000000\"", "value: \"10000000000000000\"")
	path := writeYAML(t, y)
	_, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("expected no error for value key, got: %v", err)
	}
}

func TestValidateSingle_WaitForReceiptRoundtrip(t *testing.T) {
	// waitForReceipt: true should round-trip through YAML.
	y := strings.ReplaceAll(minimalSingleYAML, "rateMode:", "waitForReceipt: true\n    rateMode:")
	path := writeYAML(t, y)
	cfg, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("LoadSingleFromFile: %v", err)
	}
	if !cfg.TxModes.Single.WaitForReceipt {
		t.Errorf("WaitForReceipt = false, want true")
	}

	// Omission defaults to false.
	path2 := writeYAML(t, minimalSingleYAML)
	cfg2, err := LoadSingleFromFile(path2)
	if err != nil {
		t.Fatalf("LoadSingleFromFile (no waitForReceipt): %v", err)
	}
	if cfg2.TxModes.Single.WaitForReceipt {
		t.Errorf("WaitForReceipt = true when omitted, want false")
	}
}

func TestApplyDefaults_ProgressRefresh(t *testing.T) {
	path := writeYAML(t, minimalBase)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if cfg.Transport.ProgressRefreshMs != 100 {
		t.Errorf("ProgressRefreshMs = %d, want 100", cfg.Transport.ProgressRefreshMs)
	}
}

func TestValidateSingle_ProgressRefreshMustBePositive(t *testing.T) {
	// Load a valid config then manually zero out ProgressRefreshMs to bypass
	// applyDefaults, simulating a negative value that would not be defaulted.
	path := writeYAML(t, minimalSingleYAML)
	cfg, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("setup: LoadSingleFromFile: %v", err)
	}
	// Force to 0 after defaulting to verify ValidateSingle catches it.
	cfg.Transport.ProgressRefreshMs = 0
	err = cfg.ValidateSingle()
	if err == nil {
		t.Fatal("expected error when progressRefreshMs=0, got nil")
	}
	if !strings.Contains(err.Error(), "progressRefreshMs") {
		t.Errorf("error should mention progressRefreshMs: %v", err)
	}
}

func TestApplyDefaults_ReceiptFields(t *testing.T) {
	path := writeYAML(t, minimalBase)
	cfg, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if cfg.Transport.ReceiptTimeoutMs != 30000 {
		t.Errorf("ReceiptTimeoutMs = %d, want 30000", cfg.Transport.ReceiptTimeoutMs)
	}
	if cfg.Transport.ReceiptPollMs != 500 {
		t.Errorf("ReceiptPollMs = %d, want 500", cfg.Transport.ReceiptPollMs)
	}
}

func TestValidate_ReceiptPollGreaterThanTimeout(t *testing.T) {
	y := minimalBase + `
transport:
  receiptPollMs: 1000
  receiptTimeoutMs: 500
`
	path := writeYAML(t, y)
	_, err := LoadFromFile(path)
	if err == nil {
		t.Fatal("expected error when receiptPollMs > receiptTimeoutMs, got nil")
	}
	if !strings.Contains(err.Error(), "receiptPollMs") {
		t.Errorf("error should mention receiptPollMs: %v", err)
	}
}

// ─── Multi tests ──────────────────────────────────────────────────────────────

const minimalMultiYAML = `
rpc:
  url: "http://127.0.0.1:8545"
transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
txModes:
  multi:
    kind: eth_transfer
    keyCount: 5
    waitForReceipt: true
    params:
      to: "0x4337E2176caca2eead8Da81046eB7be30B12BA3a"
      nativeValue: "0"
    rateMode:
      kind: count
      count: 30
`

func TestLoadMulti_Minimal(t *testing.T) {
	path := writeYAML(t, minimalMultiYAML)
	cfg, err := LoadMultiFromFile(path)
	if err != nil {
		t.Fatalf("LoadMultiFromFile: unexpected error: %v", err)
	}
	if cfg.TxModes.Multi == nil {
		t.Fatal("txModes.multi is nil after load")
	}
	if cfg.TxModes.Multi.Kind != "eth_transfer" {
		t.Errorf("kind: got %q, want %q", cfg.TxModes.Multi.Kind, "eth_transfer")
	}
	if cfg.TxModes.Multi.KeyCount != 5 {
		t.Errorf("keyCount: got %d, want 5", cfg.TxModes.Multi.KeyCount)
	}
	if cfg.TxModes.Multi.RateMode.Count != 30 {
		t.Errorf("rateMode.count: got %d, want 30", cfg.TxModes.Multi.RateMode.Count)
	}
}

func TestValidateMulti_RejectsMissingMulti(t *testing.T) {
	y := `
rpc:
  url: "http://127.0.0.1:8545"
transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
`
	path := writeYAML(t, y)
	_, err := LoadMultiFromFile(path)
	if err == nil {
		t.Fatal("expected error for missing txModes.multi, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.multi is required") {
		t.Errorf("error should mention txModes.multi is required: %v", err)
	}
}

func TestValidateMulti_RejectsKeyCountZero(t *testing.T) {
	y := strings.ReplaceAll(minimalMultiYAML, "keyCount: 5", "keyCount: 0")
	path := writeYAML(t, y)
	_, err := LoadMultiFromFile(path)
	if err == nil {
		t.Fatal("expected error for keyCount=0, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.multi.keyCount") {
		t.Errorf("error should mention txModes.multi.keyCount: %v", err)
	}
}

func TestValidateMulti_RejectsKeyCountTooHigh(t *testing.T) {
	y := strings.ReplaceAll(minimalMultiYAML, "keyCount: 5", "keyCount: 2001")
	path := writeYAML(t, y)
	_, err := LoadMultiFromFile(path)
	if err == nil {
		t.Fatal("expected error for keyCount=2001, got nil")
	}
	if !strings.Contains(err.Error(), "txModes.multi.keyCount") {
		t.Errorf("error should mention txModes.multi.keyCount: %v", err)
	}
}

func TestValidateSingle_AcceptsIntervalMode(t *testing.T) {
	y := strings.ReplaceAll(
		minimalSingleYAML,
		"rateMode:\n      kind: count\n      count: 10",
		"rateMode:\n      kind: interval\n      intervalMs: 1000",
	)
	path := writeYAML(t, y)
	cfg, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("LoadSingleFromFile: unexpected error: %v", err)
	}
	if cfg.TxModes.Single.RateMode.Kind != "interval" {
		t.Errorf("kind: got %q, want interval", cfg.TxModes.Single.RateMode.Kind)
	}
	if cfg.TxModes.Single.RateMode.IntervalMs != 1000 {
		t.Errorf("intervalMs: got %d, want 1000", cfg.TxModes.Single.RateMode.IntervalMs)
	}
}

func TestValidateSingle_RejectsIntervalMissingIntervalMs(t *testing.T) {
	y := strings.ReplaceAll(
		minimalSingleYAML,
		"rateMode:\n      kind: count\n      count: 10",
		"rateMode:\n      kind: interval",
	)
	path := writeYAML(t, y)
	_, err := LoadSingleFromFile(path)
	if err == nil {
		t.Fatal("expected error for interval kind with no intervalMs, got nil")
	}
	if !strings.Contains(err.Error(), "intervalMs") {
		t.Errorf("error should mention intervalMs: %v", err)
	}
}

func TestValidateMulti_AcceptsIntervalMode(t *testing.T) {
	y := strings.ReplaceAll(
		minimalMultiYAML,
		"rateMode:\n      kind: count\n      count: 30",
		"rateMode:\n      kind: interval\n      intervalMs: 2500",
	)
	path := writeYAML(t, y)
	cfg, err := LoadMultiFromFile(path)
	if err != nil {
		t.Fatalf("LoadMultiFromFile: unexpected error: %v", err)
	}
	if cfg.TxModes.Multi.RateMode.Kind != "interval" {
		t.Errorf("kind: got %q, want interval", cfg.TxModes.Multi.RateMode.Kind)
	}
	if cfg.TxModes.Multi.RateMode.IntervalMs != 2500 {
		t.Errorf("intervalMs: got %d, want 2500", cfg.TxModes.Multi.RateMode.IntervalMs)
	}
}

func TestValidateMulti_RejectsIntervalMissingIntervalMs(t *testing.T) {
	y := strings.ReplaceAll(
		minimalMultiYAML,
		"rateMode:\n      kind: count\n      count: 30",
		"rateMode:\n      kind: interval",
	)
	path := writeYAML(t, y)
	_, err := LoadMultiFromFile(path)
	if err == nil {
		t.Fatal("expected error for interval kind with no intervalMs, got nil")
	}
	if !strings.Contains(err.Error(), "intervalMs") {
		t.Errorf("error should mention intervalMs: %v", err)
	}
}

func TestSingleMasterKey_NoEnvFallthrough(t *testing.T) {
	// Set the env var that sponsor mode would use
	t.Setenv("EVM_HIVE_MASTER_KEY", "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")

	path := writeYAML(t, minimalSingleYAML)
	cfg, err := LoadSingleFromFile(path)
	if err != nil {
		t.Fatalf("LoadSingleFromFile: %v", err)
	}

	key, err := cfg.SingleMasterKey()
	if err != nil {
		t.Fatalf("SingleMasterKey: %v", err)
	}

	// Must return the YAML value, NOT the env value
	wantYAML := "2a80cfc562233ec8b78f923f592f6fbaae78c3f3484896227bca901f09af5ad7"
	if key != wantYAML {
		t.Errorf("SingleMasterKey() = %q, want YAML value %q (env var must not override single mode)", key, wantYAML)
	}
}
