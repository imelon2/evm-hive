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

// minimalValidYAML returns a minimal valid YAML config string with optional overrides.
const minimalBase = `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 100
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
		{"walletPool.multicallThreshold", cfg.WalletPool.MulticallThreshold, 10},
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

func TestRejectUnknownKind(t *testing.T) {
	yaml := strings.ReplaceAll(minimalBase, "kind: eth_transfer", "kind: foo")
	path := writeYAML(t, yaml)
	_, err := LoadFromFile(path)
	if err == nil {
		t.Fatal("expected error for unknown txMode.kind, got nil")
	}
	if !strings.Contains(err.Error(), "txMode.kind") {
		t.Errorf("error should mention txMode.kind: %v", err)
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

func TestRejectPrebuildWithoutCount(t *testing.T) {
	yaml := minimalBase + `  prebuild: true
` + `
rateMode:
  kind: duration
  durationMs: 5000
`
	// Build a fresh config with prebuild=true and rateMode.kind=duration
	full := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  prebuild: true
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: duration
  durationMs: 5000
`
	_ = yaml
	path := writeYAML(t, full)
	_, err := LoadFromFile(path)
	if err == nil {
		t.Fatal("expected error for prebuild=true with rateMode.kind=duration, got nil")
	}
	if !strings.Contains(err.Error(), "prebuild") {
		t.Errorf("error should mention prebuild: %v", err)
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
			y := minimalBase + "funding:\n  nativeValue: \"1000\"\n  maxGasPerBatch: " + tc.maxGas + "\n"
			// Override the whole funding block properly
			base := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
  maxGasPerBatch: ` + tc.maxGas + `
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 100
`
			_ = y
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
	y := minimalBase + `
walletPool:
  size: 10
  seed: "original seed phrase here"
`
	// Use a fresh complete yaml with seed set
	full := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
  seed: "original seed"
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 100
`
	_ = y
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

	t.Run("env set returns value", func(t *testing.T) {
		t.Setenv("EVM_HIVE_MASTER_KEY", "0xdeadbeef")
		key, err := cfg.MasterKey()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if key != "0xdeadbeef" {
			t.Errorf("got %q, want %q", key, "0xdeadbeef")
		}
	})

	t.Run("env unset returns error", func(t *testing.T) {
		os.Unsetenv("EVM_HIVE_MASTER_KEY")
		_, err := cfg.MasterKey()
		if err == nil {
			t.Error("expected error when env var not set, got nil")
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

func TestRateModeCoherence(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		wantErr  bool
		errField string
	}{
		{
			name: "count kind with count=0 -> error",
			yaml: `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 0
`,
			wantErr:  true,
			errField: "rateMode.count",
		},
		{
			name: "hybrid with durationMs=0 -> error",
			yaml: `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: hybrid
  targetRps: 100
  durationMs: 0
`,
			wantErr:  true,
			errField: "rateMode.durationMs",
		},
		{
			name: "duration kind with durationMs>0 -> ok",
			yaml: `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: duration
  durationMs: 5000
`,
			wantErr: false,
		},
		{
			name: "targetRps kind with targetRps>0 -> ok",
			yaml: `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: targetRps
  targetRps: 50
`,
			wantErr: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeYAML(t, tc.yaml)
			_, err := LoadFromFile(path)
			if tc.wantErr && err == nil {
				t.Errorf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tc.wantErr && err != nil && tc.errField != "" {
				if !strings.Contains(err.Error(), tc.errField) {
					t.Errorf("error should mention %q: %v", tc.errField, err)
				}
			}
		})
	}
}

func TestTxModeParamsMissing(t *testing.T) {
	// eth_transfer missing "to"
	y := `
rpc:
  url: "http://localhost:8545"
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 100
`
	path := writeYAML(t, y)
	_, err := LoadFromFile(path)
	if err == nil {
		t.Fatal("expected error for missing 'to' param, got nil")
	}
	if !strings.Contains(err.Error(), "txMode.params.to") {
		t.Errorf("error should mention txMode.params.to: %v", err)
	}
}

func TestRejectsNonHTTPScheme(t *testing.T) {
	baseYAML := func(url string) string {
		return `
walletPool:
  size: 10
funding:
  nativeValue: "1000000000000000000"
txMode:
  kind: eth_transfer
  params:
    to: "0xDead000000000000000000000000000000000000"
    value: "1000000000000000000"
rateMode:
  kind: count
  count: 100
rpc:
  url: "` + url + `"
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
