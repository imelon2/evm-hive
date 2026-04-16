package config

import (
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"gopkg.in/yaml.v3"
)

// MulticallBatchCap is the hard cap on multicall batch size; never configurable.
const MulticallBatchCap = 250

// Config is the top-level configuration struct.
type Config struct {
	RPC          RPCConfig        `yaml:"rpc"`
	Transport    TransportConfig  `yaml:"transport"`
	WalletPool   WalletPoolConfig `yaml:"walletPool"`
	Funding      FundingConfig    `yaml:"sponsor"`
	TxModes      TxModesConfig    `yaml:"txModes,omitempty"`
	ReadRpcTasks []ReadRpcTask    `yaml:"readRpcTasks"`
	TUI          TUIConfig        `yaml:"tui"`
	Runtime      RuntimeConfig    `yaml:"runtime"`
}

type RPCConfig struct {
	URL           string `yaml:"url"`
	DialTimeoutMs int    `yaml:"dialTimeoutMs"` // default 10000
}

type TransportConfig struct {
	SendTimeoutMs             int `yaml:"sendTimeoutMs"`             // default 10000
	InflightPerWallet         int `yaml:"inflightPerWallet"`         // default 1
	ReadMaxIdleConnsPerHost   int `yaml:"readMaxIdleConnsPerHost"`   // default 32
	SenderMaxIdleConnsPerHost int `yaml:"senderMaxIdleConnsPerHost"` // default 256
	ReceiptTimeoutMs          int `yaml:"receiptTimeoutMs"`          // default 30000; used when waitForReceipt=true
	ReceiptPollMs             int `yaml:"receiptPollMs"`             // default 500;   used when waitForReceipt=true
	ProgressRefreshMs         int `yaml:"progressRefreshMs"`         // default 100; progress bar refresh interval
}

type WalletPoolConfig struct {
	Seed string `yaml:"seed"` // mnemonic or raw seed; may be overridden by EVM_HIVE_SEED env
	Size int    `yaml:"size"` // 1..2000
}

type ERC20Fund struct {
	Contract string `yaml:"contract"`
	Amount   string `yaml:"amount"` // decimal string
}

type FundingConfig struct {
	MasterKeyEnvVar  string     `yaml:"masterKeyEnvVar"` // defaults to "EVM_HIVE_MASTER_KEY"
	MasterKey        string     `yaml:"masterKey"`       // inline fallback; env var takes precedence
	NativeValue      string     `yaml:"nativeValue"`     // wei, decimal string
	ERC20            *ERC20Fund `yaml:"erc20,omitempty"`
	MulticallAddress string     `yaml:"multicallAddress"` // default 0xcA11bde05977b3631167028862bE2a173976CA11
	MaxGasPerBatch   uint64     `yaml:"maxGasPerBatch"`   // default 8_000_000; must be > 21000
}

// TxModeConfig is a reusable DTO used by sender.NewBuilder and rate.New.
type TxModeConfig struct {
	Kind     string         `yaml:"kind"`     // eth_transfer | erc20_transfer | raw_call | deploy
	Params   map[string]any `yaml:"params"`   // kind-specific
	Prebuild bool           `yaml:"prebuild"` // only valid when RateMode.Kind == "count"
}

// RateModeConfig is a reusable DTO used by rate.New.
type RateModeConfig struct {
	Kind       string `yaml:"kind"`       // duration | count | targetRps | hybrid | interval
	DurationMs int    `yaml:"durationMs"` // required for duration/hybrid
	Count      int    `yaml:"count"`      // required for count
	TargetRps  int    `yaml:"targetRps"`  // required for targetRps/hybrid
	IntervalMs int    `yaml:"intervalMs"` // required for interval
}

// SingleTxConfig holds configuration for the single-wallet tx loop subcommand.
type SingleTxConfig struct {
	Kind           string         `yaml:"kind"`
	MasterKey      string         `yaml:"masterKey"`
	Params         map[string]any `yaml:"params"`
	RateMode       RateModeConfig `yaml:"rateMode"`
	WaitForReceipt bool           `yaml:"waitForReceipt"` // default false
}

// MultiTxConfig holds configuration for the multi-wallet tx loop subcommand.
type MultiTxConfig struct {
	Kind           string         `yaml:"kind"`
	KeyCount       int            `yaml:"keyCount"`
	WaitForReceipt bool           `yaml:"waitForReceipt"`
	Params         map[string]any `yaml:"params"`
	RateMode       RateModeConfig `yaml:"rateMode"`
}

// TxModesConfig groups the single and multi tx mode configurations.
type TxModesConfig struct {
	Single *SingleTxConfig `yaml:"single,omitempty"`
	Multi  *MultiTxConfig  `yaml:"multi,omitempty"`
}

type ReadRpcTask struct {
	Method     string         `yaml:"method"`
	IntervalMs int            `yaml:"intervalMs"`
	Args       map[string]any `yaml:"args"` // can contain template strings
}

type TUIConfig struct {
	RefreshMs int `yaml:"refreshMs"` // default 500
}

type RuntimeConfig struct {
	GracefulDrainSeconds int `yaml:"gracefulDrainSeconds"` // default 5
}

// LoadFromFile reads YAML from path, applies defaults, applies env overrides, then validates.
func LoadFromFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read file %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}
	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// MasterKey resolves the master private key with the following precedence:
//  1. The env var named by cfg.Funding.MasterKeyEnvVar (default "EVM_HIVE_MASTER_KEY") — if set and non-empty.
//  2. cfg.Funding.MasterKey (inline YAML field) — if set and non-empty.
//
// Returns an error if both sources are empty, naming both lookup paths.
func (c *Config) MasterKey() (string, error) {
	envVar := c.Funding.MasterKeyEnvVar
	if envVar == "" {
		envVar = "EVM_HIVE_MASTER_KEY"
	}
	if val := os.Getenv(envVar); val != "" {
		return val, nil
	}
	if c.Funding.MasterKey != "" {
		return c.Funding.MasterKey, nil
	}
	return "", fmt.Errorf("config: master key not set: env var %q is empty and funding.masterKey is not set in config", envVar)
}

// SingleMasterKey returns the master key for single mode from cfg.TxModes.Single.MasterKey.
// It strips an optional 0x prefix. No env var override; no sponsor fallthrough.
func (c *Config) SingleMasterKey() (string, error) {
	if c.TxModes.Single == nil {
		return "", fmt.Errorf("config: txModes.single is nil")
	}
	key := c.TxModes.Single.MasterKey
	if key == "" {
		return "", fmt.Errorf("config: txModes.single.masterKey is empty")
	}
	key = strings.TrimPrefix(strings.TrimPrefix(key, "0x"), "0X")
	return key, nil
}

func applyDefaults(cfg *Config) {
	if cfg.RPC.DialTimeoutMs == 0 {
		cfg.RPC.DialTimeoutMs = 10000
	}
	if cfg.Transport.SendTimeoutMs == 0 {
		cfg.Transport.SendTimeoutMs = 10000
	}
	if cfg.Transport.InflightPerWallet == 0 {
		cfg.Transport.InflightPerWallet = 1
	}
	if cfg.Transport.ReadMaxIdleConnsPerHost == 0 {
		cfg.Transport.ReadMaxIdleConnsPerHost = 32
	}
	if cfg.Transport.SenderMaxIdleConnsPerHost == 0 {
		cfg.Transport.SenderMaxIdleConnsPerHost = 256
	}
	if cfg.Transport.ReceiptTimeoutMs == 0 {
		cfg.Transport.ReceiptTimeoutMs = 30000
	}
	if cfg.Transport.ReceiptPollMs == 0 {
		cfg.Transport.ReceiptPollMs = 500
	}
	if cfg.Transport.ProgressRefreshMs == 0 {
		cfg.Transport.ProgressRefreshMs = 100
	}
	if cfg.Funding.MasterKeyEnvVar == "" {
		cfg.Funding.MasterKeyEnvVar = "EVM_HIVE_MASTER_KEY"
	}
	if cfg.Funding.MulticallAddress == "" {
		cfg.Funding.MulticallAddress = "0xcA11bde05977b3631167028862bE2a173976CA11"
	}
	if cfg.Funding.MaxGasPerBatch == 0 {
		cfg.Funding.MaxGasPerBatch = 8_000_000
	}
	if cfg.TUI.RefreshMs == 0 {
		cfg.TUI.RefreshMs = 500
	}
	if cfg.Runtime.GracefulDrainSeconds == 0 {
		cfg.Runtime.GracefulDrainSeconds = 5
	}
}

func applyEnvOverrides(cfg *Config) {
	if seed := os.Getenv("EVM_HIVE_SEED"); seed != "" {
		cfg.WalletPool.Seed = seed
	}
}

var validTxModeKinds = map[string]bool{
	"eth_transfer":   true,
	"erc20_transfer": true,
	"raw_call":       true,
	"deploy":         true,
}

var validRateModeKinds = map[string]bool{
	"duration":  true,
	"count":     true,
	"targetRps": true,
	"hybrid":    true,
	"interval":  true,
}

func validate(cfg *Config) error {
	var errs []error

	// rpc.url
	if cfg.RPC.URL == "" {
		errs = append(errs, fmt.Errorf("field rpc.url: must be non-empty"))
	} else {
		parsed, parseErr := url.Parse(cfg.RPC.URL)
		if parseErr != nil {
			errs = append(errs, fmt.Errorf("field rpc.url: invalid URL: %w", parseErr))
		} else {
			validSchemes := map[string]bool{"http": true, "https": true, "ws": true, "wss": true}
			if !validSchemes[parsed.Scheme] {
				errs = append(errs, fmt.Errorf("field rpc.url: scheme %q is not allowed; must be one of http, https, ws, wss", parsed.Scheme))
			}
		}
	}

	// walletPool.size
	if cfg.WalletPool.Size < 1 || cfg.WalletPool.Size > 2000 {
		errs = append(errs, fmt.Errorf("field walletPool.size: must be in [1, 2000], got %d", cfg.WalletPool.Size))
	}

	// funding.multicallAddress
	if !common.IsHexAddress(cfg.Funding.MulticallAddress) {
		errs = append(errs, fmt.Errorf("field funding.multicallAddress: invalid hex address %q", cfg.Funding.MulticallAddress))
	}

	// funding.maxGasPerBatch
	if cfg.Funding.MaxGasPerBatch <= 21000 {
		errs = append(errs, fmt.Errorf("field funding.maxGasPerBatch: must be > 21000, got %d", cfg.Funding.MaxGasPerBatch))
	}

	// funding.nativeValue
	if cfg.Funding.NativeValue == "" {
		errs = append(errs, fmt.Errorf("field funding.nativeValue: must be non-empty"))
	} else {
		n := new(big.Int)
		if _, ok := n.SetString(cfg.Funding.NativeValue, 10); !ok {
			errs = append(errs, fmt.Errorf("field funding.nativeValue: must be a decimal integer, got %q", cfg.Funding.NativeValue))
		}
	}

	// readRpcTasks
	for i, task := range cfg.ReadRpcTasks {
		if task.Method == "" {
			errs = append(errs, fmt.Errorf("field readRpcTasks[%d].method: must be non-empty", i))
		}
		if task.IntervalMs <= 0 {
			errs = append(errs, fmt.Errorf("field readRpcTasks[%d].intervalMs: must be > 0, got %d", i, task.IntervalMs))
		}
	}

	// transport fields (all must be > 0 after defaulting)
	if cfg.Transport.SendTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.sendTimeoutMs: must be > 0, got %d", cfg.Transport.SendTimeoutMs))
	}
	if cfg.Transport.InflightPerWallet <= 0 {
		errs = append(errs, fmt.Errorf("field transport.inflightPerWallet: must be > 0, got %d", cfg.Transport.InflightPerWallet))
	}
	if cfg.Transport.ReadMaxIdleConnsPerHost <= 0 {
		errs = append(errs, fmt.Errorf("field transport.readMaxIdleConnsPerHost: must be > 0, got %d", cfg.Transport.ReadMaxIdleConnsPerHost))
	}
	if cfg.Transport.SenderMaxIdleConnsPerHost <= 0 {
		errs = append(errs, fmt.Errorf("field transport.senderMaxIdleConnsPerHost: must be > 0, got %d", cfg.Transport.SenderMaxIdleConnsPerHost))
	}
	if cfg.Transport.ReceiptTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptTimeoutMs: must be > 0, got %d", cfg.Transport.ReceiptTimeoutMs))
	}
	if cfg.Transport.ReceiptPollMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs: must be > 0, got %d", cfg.Transport.ReceiptPollMs))
	}
	if cfg.Transport.ReceiptPollMs > cfg.Transport.ReceiptTimeoutMs {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs (%d) must be <= transport.receiptTimeoutMs (%d)", cfg.Transport.ReceiptPollMs, cfg.Transport.ReceiptTimeoutMs))
	}
	if cfg.Transport.ProgressRefreshMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.progressRefreshMs: must be > 0, got %d", cfg.Transport.ProgressRefreshMs))
	}

	return errors.Join(errs...)
}

// validateRPCURL validates the rpc.url field.
func validateRPCURL(rpcURL string, errs *[]error) {
	if rpcURL == "" {
		*errs = append(*errs, fmt.Errorf("field rpc.url: must be non-empty"))
		return
	}
	parsed, parseErr := url.Parse(rpcURL)
	if parseErr != nil {
		*errs = append(*errs, fmt.Errorf("field rpc.url: invalid URL: %w", parseErr))
		return
	}
	validSchemes := map[string]bool{"http": true, "https": true, "ws": true, "wss": true}
	if !validSchemes[parsed.Scheme] {
		*errs = append(*errs, fmt.Errorf("field rpc.url: scheme %q is not allowed; must be one of http, https, ws, wss", parsed.Scheme))
	}
}

// validateRateModeConfig checks the RateModeConfig sub-struct with the given field prefix.
func validateRateModeConfig(rm RateModeConfig, prefix string, errs *[]error) {
	if !validRateModeKinds[rm.Kind] {
		*errs = append(*errs, fmt.Errorf("field %s.kind: invalid value %q, must be one of duration, count, targetRps, hybrid, interval", prefix, rm.Kind))
		return
	}
	switch rm.Kind {
	case "duration":
		if rm.DurationMs <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.durationMs: must be > 0 for kind \"duration\", got %d", prefix, rm.DurationMs))
		}
	case "count":
		if rm.Count <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.count: must be > 0 for kind \"count\", got %d", prefix, rm.Count))
		}
	case "targetRps":
		if rm.TargetRps <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.targetRps: must be > 0 for kind \"targetRps\", got %d", prefix, rm.TargetRps))
		}
	case "hybrid":
		if rm.TargetRps <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.targetRps: must be > 0 for kind \"hybrid\", got %d", prefix, rm.TargetRps))
		}
		if rm.DurationMs <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.durationMs: must be > 0 for kind \"hybrid\", got %d", prefix, rm.DurationMs))
		}
	case "interval":
		if rm.IntervalMs <= 0 {
			*errs = append(*errs, fmt.Errorf("field %s.intervalMs: must be > 0 for kind \"interval\", got %d", prefix, rm.IntervalMs))
		}
	}
}

// isValidMasterKeyHex returns true if s (after stripping 0x/0X) is exactly 64 hex chars.
func isValidMasterKeyHex(s string) bool {
	stripped := strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(stripped) != 64 {
		return false
	}
	for _, c := range stripped {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// ValidateSingle checks only the fields required by the single subcommand.
func (c *Config) ValidateSingle() error {
	var errs []error

	// rpc.url
	validateRPCURL(c.RPC.URL, &errs)

	// transport
	if c.Transport.SendTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.sendTimeoutMs: must be > 0, got %d", c.Transport.SendTimeoutMs))
	}
	if c.Transport.SenderMaxIdleConnsPerHost <= 0 {
		errs = append(errs, fmt.Errorf("field transport.senderMaxIdleConnsPerHost: must be > 0, got %d", c.Transport.SenderMaxIdleConnsPerHost))
	}
	if c.Transport.ReceiptTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptTimeoutMs: must be > 0, got %d", c.Transport.ReceiptTimeoutMs))
	}
	if c.Transport.ReceiptPollMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs: must be > 0, got %d", c.Transport.ReceiptPollMs))
	}
	if c.Transport.ReceiptPollMs > c.Transport.ReceiptTimeoutMs {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs (%d) must be <= transport.receiptTimeoutMs (%d)", c.Transport.ReceiptPollMs, c.Transport.ReceiptTimeoutMs))
	}
	if c.Transport.ProgressRefreshMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.progressRefreshMs: must be > 0, got %d", c.Transport.ProgressRefreshMs))
	}

	// txModes.single required
	if c.TxModes.Single == nil {
		errs = append(errs, fmt.Errorf("txModes.single is required"))
		return errors.Join(errs...)
	}

	s := c.TxModes.Single

	// kind
	if !validTxModeKinds[s.Kind] {
		errs = append(errs, fmt.Errorf("field txModes.single.kind: invalid value %q, must be one of eth_transfer, erc20_transfer, raw_call, deploy", s.Kind))
	} else {
		// per-kind required params
		switch s.Kind {
		case "eth_transfer":
			if s.Params == nil {
				errs = append(errs, fmt.Errorf("field txModes.single.params.to: required key missing for kind %q", s.Kind))
				errs = append(errs, fmt.Errorf("field txModes.single.params: nativeValue or value required for kind %q", s.Kind))
			} else {
				if _, ok := s.Params["to"]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.single.params.to: required key missing for kind %q", s.Kind))
				}
				_, hasNative := s.Params["nativeValue"]
				_, hasValue := s.Params["value"]
				if !hasNative && !hasValue {
					errs = append(errs, fmt.Errorf("field txModes.single.params: nativeValue or value required for kind %q", s.Kind))
				}
			}
		case "erc20_transfer":
			for _, key := range []string{"contract", "to", "amount"} {
				if s.Params == nil {
					errs = append(errs, fmt.Errorf("field txModes.single.params.%s: required key missing for kind %q", key, s.Kind))
				} else if _, ok := s.Params[key]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.single.params.%s: required key missing for kind %q", key, s.Kind))
				}
			}
		case "raw_call":
			for _, key := range []string{"to", "data"} {
				if s.Params == nil {
					errs = append(errs, fmt.Errorf("field txModes.single.params.%s: required key missing for kind %q", key, s.Kind))
				} else if _, ok := s.Params[key]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.single.params.%s: required key missing for kind %q", key, s.Kind))
				}
			}
		case "deploy":
			if s.Params == nil {
				errs = append(errs, fmt.Errorf("field txModes.single.params.bytecode: required key missing for kind %q", s.Kind))
			} else if _, ok := s.Params["bytecode"]; !ok {
				errs = append(errs, fmt.Errorf("field txModes.single.params.bytecode: required key missing for kind %q", s.Kind))
			}
		}
	}

	// masterKey
	if s.MasterKey == "" {
		errs = append(errs, fmt.Errorf("field txModes.single.masterKey: must be non-empty"))
	} else if !isValidMasterKeyHex(s.MasterKey) {
		errs = append(errs, fmt.Errorf("field txModes.single.masterKey: must be 64 hex chars (optionally 0x-prefixed), got %q", s.MasterKey))
	}

	// rateMode
	validateRateModeConfig(s.RateMode, "txModes.single.rateMode", &errs)

	// inflightPerWallet single-mode advisory clamp (already defaulted to 1 by applyDefaults)
	// No error — just a warning logged at load time if > 1.

	return errors.Join(errs...)
}

// ValidateSponsor checks only the fields required by the sponsor subcommand:
// rpc.url scheme, transport.sendTimeoutMs, sponsor.nativeValue, and
// sponsor.multicallAddress. It deliberately skips walletPool, txMode,
// rateMode, readRpcTasks, tui, and runtime so that a sponsor-only YAML loads
// cleanly.
func (c *Config) ValidateSponsor() error {
	var errs []error

	// rpc.url
	if c.RPC.URL == "" {
		errs = append(errs, fmt.Errorf("field rpc.url: must be non-empty"))
	} else {
		parsed, parseErr := url.Parse(c.RPC.URL)
		if parseErr != nil {
			errs = append(errs, fmt.Errorf("field rpc.url: invalid URL: %w", parseErr))
		} else {
			validSchemes := map[string]bool{"http": true, "https": true, "ws": true, "wss": true}
			if !validSchemes[parsed.Scheme] {
				errs = append(errs, fmt.Errorf("field rpc.url: scheme %q is not allowed; must be one of http, https, ws, wss", parsed.Scheme))
			}
		}
	}

	// transport.sendTimeoutMs
	if c.Transport.SendTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.sendTimeoutMs: must be > 0, got %d", c.Transport.SendTimeoutMs))
	}

	// sponsor.nativeValue
	if c.Funding.NativeValue == "" {
		errs = append(errs, fmt.Errorf("field sponsor.nativeValue: must be non-empty"))
	} else {
		n := new(big.Int)
		if _, ok := n.SetString(c.Funding.NativeValue, 10); !ok || n.Sign() <= 0 {
			errs = append(errs, fmt.Errorf("field sponsor.nativeValue: must be a positive decimal integer, got %q", c.Funding.NativeValue))
		}
	}

	// sponsor.multicallAddress
	if !common.IsHexAddress(c.Funding.MulticallAddress) {
		errs = append(errs, fmt.Errorf("field sponsor.multicallAddress: invalid hex address %q", c.Funding.MulticallAddress))
	}

	return errors.Join(errs...)
}

// LoadSponsorFromFile reads YAML from path, applies defaults, applies env
// overrides, then calls ValidateSponsor instead of the full validate. Use this
// for the sponsor subcommand so that a sponsor-only YAML (no walletPool,
// txMode, rateMode, etc.) loads cleanly.
func LoadSponsorFromFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read file %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}
	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	if err := cfg.ValidateSponsor(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ValidateMulti checks only the fields required by the multi subcommand.
func (c *Config) ValidateMulti() error {
	var errs []error

	// rpc.url
	validateRPCURL(c.RPC.URL, &errs)

	// transport
	if c.Transport.SendTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.sendTimeoutMs: must be > 0, got %d", c.Transport.SendTimeoutMs))
	}
	if c.Transport.SenderMaxIdleConnsPerHost <= 0 {
		errs = append(errs, fmt.Errorf("field transport.senderMaxIdleConnsPerHost: must be > 0, got %d", c.Transport.SenderMaxIdleConnsPerHost))
	}
	if c.Transport.ReceiptTimeoutMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptTimeoutMs: must be > 0, got %d", c.Transport.ReceiptTimeoutMs))
	}
	if c.Transport.ReceiptPollMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs: must be > 0, got %d", c.Transport.ReceiptPollMs))
	}
	if c.Transport.ReceiptPollMs > c.Transport.ReceiptTimeoutMs {
		errs = append(errs, fmt.Errorf("field transport.receiptPollMs (%d) must be <= transport.receiptTimeoutMs (%d)", c.Transport.ReceiptPollMs, c.Transport.ReceiptTimeoutMs))
	}
	if c.Transport.ProgressRefreshMs <= 0 {
		errs = append(errs, fmt.Errorf("field transport.progressRefreshMs: must be > 0, got %d", c.Transport.ProgressRefreshMs))
	}

	// txModes.multi required
	if c.TxModes.Multi == nil {
		errs = append(errs, fmt.Errorf("txModes.multi is required"))
		return errors.Join(errs...)
	}

	m := c.TxModes.Multi

	// keyCount
	if m.KeyCount < 1 || m.KeyCount > 2000 {
		errs = append(errs, fmt.Errorf("field txModes.multi.keyCount: must be in [1, 2000], got %d", m.KeyCount))
	}

	// kind
	if !validTxModeKinds[m.Kind] {
		errs = append(errs, fmt.Errorf("field txModes.multi.kind: invalid value %q, must be one of eth_transfer, erc20_transfer, raw_call, deploy", m.Kind))
	} else {
		// per-kind required params
		switch m.Kind {
		case "eth_transfer":
			if m.Params == nil {
				errs = append(errs, fmt.Errorf("field txModes.multi.params.to: required key missing for kind %q", m.Kind))
				errs = append(errs, fmt.Errorf("field txModes.multi.params: nativeValue or value required for kind %q", m.Kind))
			} else {
				if _, ok := m.Params["to"]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.multi.params.to: required key missing for kind %q", m.Kind))
				}
				_, hasNative := m.Params["nativeValue"]
				_, hasValue := m.Params["value"]
				if !hasNative && !hasValue {
					errs = append(errs, fmt.Errorf("field txModes.multi.params: nativeValue or value required for kind %q", m.Kind))
				}
			}
		case "erc20_transfer":
			for _, key := range []string{"contract", "to", "amount"} {
				if m.Params == nil {
					errs = append(errs, fmt.Errorf("field txModes.multi.params.%s: required key missing for kind %q", key, m.Kind))
				} else if _, ok := m.Params[key]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.multi.params.%s: required key missing for kind %q", key, m.Kind))
				}
			}
		case "raw_call":
			for _, key := range []string{"to", "data"} {
				if m.Params == nil {
					errs = append(errs, fmt.Errorf("field txModes.multi.params.%s: required key missing for kind %q", key, m.Kind))
				} else if _, ok := m.Params[key]; !ok {
					errs = append(errs, fmt.Errorf("field txModes.multi.params.%s: required key missing for kind %q", key, m.Kind))
				}
			}
		case "deploy":
			if m.Params == nil {
				errs = append(errs, fmt.Errorf("field txModes.multi.params.bytecode: required key missing for kind %q", m.Kind))
			} else if _, ok := m.Params["bytecode"]; !ok {
				errs = append(errs, fmt.Errorf("field txModes.multi.params.bytecode: required key missing for kind %q", m.Kind))
			}
		}
	}

	// rateMode
	validateRateModeConfig(m.RateMode, "txModes.multi.rateMode", &errs)

	return errors.Join(errs...)
}

// LoadMultiFromFile reads YAML from path, applies defaults, applies env
// overrides, then calls ValidateMulti. Use this for the multi subcommand.
func LoadMultiFromFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read file %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}
	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	if err := cfg.ValidateMulti(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadSingleFromFile reads YAML from path, applies defaults, applies env
// overrides, then calls ValidateSingle. Use this for the single subcommand.
func LoadSingleFromFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read file %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}
	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	if cfg.Transport.InflightPerWallet > 1 {
		fmt.Printf("config: WARNING: transport.inflightPerWallet=%d > 1 in single mode; single-wallet nonce is serial — clamping to 1\n", cfg.Transport.InflightPerWallet)
		cfg.Transport.InflightPerWallet = 1
	}
	if err := cfg.ValidateSingle(); err != nil {
		return nil, err
	}
	return &cfg, nil
}
