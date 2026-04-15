package config

import (
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"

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
	Funding      FundingConfig    `yaml:"funding"`
	TxMode       TxModeConfig     `yaml:"txMode"`
	RateMode     RateModeConfig   `yaml:"rateMode"`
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
}

type WalletPoolConfig struct {
	Seed               string `yaml:"seed"`               // mnemonic or raw seed; may be overridden by EVM_HIVE_SEED env
	Size               int    `yaml:"size"`               // 1..2000
	MulticallThreshold int    `yaml:"multicallThreshold"` // default 10
}

type ERC20Fund struct {
	Contract string `yaml:"contract"`
	Amount   string `yaml:"amount"` // decimal string
}

type FundingConfig struct {
	MasterKeyEnvVar    string     `yaml:"masterKeyEnvVar"` // defaults to "EVM_HIVE_MASTER_KEY"
	NativeValue        string     `yaml:"nativeValue"`     // wei, decimal string
	ERC20              *ERC20Fund `yaml:"erc20,omitempty"`
	MulticallAddress   string     `yaml:"multicallAddress"`   // default 0xcA11bde05977b3631167028862bE2a173976CA11
	MaxGasPerBatch     uint64     `yaml:"maxGasPerBatch"`     // default 8_000_000; must be > 21000
	MulticallThreshold int        `yaml:"multicallThreshold"` // default 10; pools <= threshold use direct transfers
}

type TxModeConfig struct {
	Kind     string         `yaml:"kind"`     // eth_transfer | erc20_transfer | raw_call | deploy
	Params   map[string]any `yaml:"params"`   // kind-specific
	Prebuild bool           `yaml:"prebuild"` // only valid when RateMode.Kind == "count"
}

type RateModeConfig struct {
	Kind       string `yaml:"kind"`       // duration | count | targetRps | hybrid
	DurationMs int    `yaml:"durationMs"` // required for duration/hybrid
	Count      int    `yaml:"count"`      // required for count
	TargetRps  int    `yaml:"targetRps"`  // required for targetRps/hybrid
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

// MasterKey reads the master private key from the env var named by cfg.Funding.MasterKeyEnvVar.
// Returns an error if the env var is not set or is empty.
func (c *Config) MasterKey() (string, error) {
	envVar := c.Funding.MasterKeyEnvVar
	if envVar == "" {
		envVar = "EVM_HIVE_MASTER_KEY"
	}
	val := os.Getenv(envVar)
	if val == "" {
		return "", fmt.Errorf("config: master key env var %q is not set or empty", envVar)
	}
	return val, nil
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
	if cfg.WalletPool.MulticallThreshold == 0 {
		cfg.WalletPool.MulticallThreshold = 10
	}
	if cfg.Funding.MasterKeyEnvVar == "" {
		cfg.Funding.MasterKeyEnvVar = "EVM_HIVE_MASTER_KEY"
	}
	if cfg.Funding.MulticallThreshold == 0 {
		cfg.Funding.MulticallThreshold = 10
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
}

// txModeRequiredParams lists the required keys (with expected string value) per txMode kind.
var txModeRequiredParams = map[string][]string{
	"eth_transfer":   {"to", "value"},
	"erc20_transfer": {"contract", "to", "amount"},
	"raw_call":       {"to", "data"},
	"deploy":         {"bytecode"},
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

	// walletPool.multicallThreshold
	if cfg.WalletPool.MulticallThreshold < 0 {
		errs = append(errs, fmt.Errorf("field walletPool.multicallThreshold: must be >= 0, got %d", cfg.WalletPool.MulticallThreshold))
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

	// txMode.kind
	if !validTxModeKinds[cfg.TxMode.Kind] {
		errs = append(errs, fmt.Errorf("field txMode.kind: invalid value %q, must be one of eth_transfer, erc20_transfer, raw_call, deploy", cfg.TxMode.Kind))
	}

	// txMode.prebuild only valid with rateMode.kind == "count"
	if cfg.TxMode.Prebuild && cfg.RateMode.Kind != "count" {
		errs = append(errs, fmt.Errorf("field txMode.prebuild: true is only valid when rateMode.kind is \"count\", got %q", cfg.RateMode.Kind))
	}

	// txMode params required keys
	if requiredKeys, ok := txModeRequiredParams[cfg.TxMode.Kind]; ok {
		for _, key := range requiredKeys {
			val, exists := cfg.TxMode.Params[key]
			if !exists {
				errs = append(errs, fmt.Errorf("field txMode.params.%s: required key missing for kind %q", key, cfg.TxMode.Kind))
				continue
			}
			if _, isStr := val.(string); !isStr {
				errs = append(errs, fmt.Errorf("field txMode.params.%s: must be a string, got %T", key, val))
			}
		}
	}

	// rateMode.kind
	if !validRateModeKinds[cfg.RateMode.Kind] {
		errs = append(errs, fmt.Errorf("field rateMode.kind: invalid value %q, must be one of duration, count, targetRps, hybrid", cfg.RateMode.Kind))
	} else {
		switch cfg.RateMode.Kind {
		case "duration":
			if cfg.RateMode.DurationMs <= 0 {
				errs = append(errs, fmt.Errorf("field rateMode.durationMs: must be > 0 for kind \"duration\", got %d", cfg.RateMode.DurationMs))
			}
		case "count":
			if cfg.RateMode.Count <= 0 {
				errs = append(errs, fmt.Errorf("field rateMode.count: must be > 0 for kind \"count\", got %d", cfg.RateMode.Count))
			}
		case "targetRps":
			if cfg.RateMode.TargetRps <= 0 {
				errs = append(errs, fmt.Errorf("field rateMode.targetRps: must be > 0 for kind \"targetRps\", got %d", cfg.RateMode.TargetRps))
			}
		case "hybrid":
			if cfg.RateMode.TargetRps <= 0 {
				errs = append(errs, fmt.Errorf("field rateMode.targetRps: must be > 0 for kind \"hybrid\", got %d", cfg.RateMode.TargetRps))
			}
			if cfg.RateMode.DurationMs <= 0 {
				errs = append(errs, fmt.Errorf("field rateMode.durationMs: must be > 0 for kind \"hybrid\", got %d", cfg.RateMode.DurationMs))
			}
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

	return errors.Join(errs...)
}
