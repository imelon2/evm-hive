package runnerui

import (
	"bytes"
	"math/big"
	"strings"
	"testing"

	"github.com/danal/evm-hive/internal/config"
)

func TestChainName(t *testing.T) {
	cases := []struct {
		id   *big.Int
		want string
	}{
		{big.NewInt(1), "mainnet"},
		{big.NewInt(11155111), "sepolia"},
		{big.NewInt(31337), "anvil"},
		{big.NewInt(1337), "local"},
		{big.NewInt(17000), "holesky"},
		{nil, "unknown"},
		{big.NewInt(42161), "unknown"},
	}
	for _, c := range cases {
		if got := ChainName(c.id); got != c.want {
			t.Errorf("ChainName(%v) = %q, want %q", c.id, got, c.want)
		}
	}
}

func TestPrintHeader_ReceiptDetailsOn(t *testing.T) {
	var buf bytes.Buffer
	PrintHeader(&buf, HeaderInfo{
		Mode:             "single",
		Endpoint:         "http://127.0.0.1:8545",
		ChainID:          big.NewInt(31337),
		ProbeTxType:      "legacy",
		EffectiveTxType:  "legacy",
		WaitForReceipt:   true,
		ReceiptTimeoutMs: 30000,
		ReceiptPollMs:    500,
		ModeSummary:      "count=10",
		Wallets:          []string{"0xabcd..1234"},
	})
	out := buf.String()
	if !strings.Contains(out, "30000ms timeout") || !strings.Contains(out, "500ms poll") {
		t.Errorf("receipt line missing timeout/poll: %q", out)
	}
	if !strings.Contains(out, "anvil") {
		t.Errorf("chain name missing: %q", out)
	}
}

func TestPrintHeader_ReceiptDetailsOff(t *testing.T) {
	var buf bytes.Buffer
	PrintHeader(&buf, HeaderInfo{
		Mode:            "multi",
		Endpoint:        "ws://127.0.0.1:8546",
		ChainID:         big.NewInt(1),
		ProbeTxType:     "eip1559",
		EffectiveTxType: "eip1559",
		WaitForReceipt:  false,
		ModeSummary:     "targetRps=100",
		Wallets:         []string{"a", "b", "c"},
	})
	out := buf.String()
	if !strings.Contains(out, "off") {
		t.Errorf("receipt 'off' missing: %q", out)
	}
	if !strings.Contains(out, "mainnet") {
		t.Errorf("chainID mainnet label missing: %q", out)
	}
}

func TestRateModeSummary_Interval(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.RateModeConfig
		want string
	}{
		{"interval whole seconds", config.RateModeConfig{Kind: "interval", IntervalMs: 5000}, "interval=5s"},
		{"interval sub-second", config.RateModeConfig{Kind: "interval", IntervalMs: 250}, "interval=250ms"},
		{"interval 1s", config.RateModeConfig{Kind: "interval", IntervalMs: 1000}, "interval=1s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RateModeSummary(tc.cfg)
			if got != tc.want {
				t.Errorf("RateModeSummary = %q, want %q", got, tc.want)
			}
		})
	}
}
