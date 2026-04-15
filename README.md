# evm-hive

## What it is

`evm-hive` is a Go CLI for parallel EVM transaction stress-testing. It derives a pool of HD wallets from a BIP-39 mnemonic, funds them from a master key via direct transfers or Multicall3, and then fires configurable transaction workloads (native ETH transfer, ERC-20 transfer, raw calldata, or contract deploy) at a target rate. A concurrent read-RPC scheduler fires JSON-RPC polling tasks on a dedicated HTTP client, independent of the sender path. Live metrics are displayed in a `tview` TUI when stdout is a TTY, or emitted as NDJSON when piped. The tool is purely a load generator and counter — it never evaluates or asserts on results.

## Non-goals

- Metrics export (Prometheus, OpenTelemetry, Datadog).
- Multi-endpoint or multi-chain fan-out.
- Runtime wallet top-up after depletion.
- Built-in pass/fail SLO judgment (see `docs/qa-smoke.md` for QA smoke signals).
- Transaction receipt waiting or confirmation tracking beyond funding.

## Install

```bash
# From source
go build ./cmd/evm-hive

# Or install to $GOPATH/bin
go install github.com/danal/evm-hive/cmd/evm-hive@latest
```

## Quickstart

```bash
# 1. Start a local anvil node (https://book.getfoundry.sh/anvil/)
anvil

# 2. Export the anvil default master key (account 0)
export EVM_HIVE_MASTER_KEY=0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80

# 3. Run with an example config
evm-hive --config configs/example-eth.yml

# 4. Pipe to suppress TUI and emit NDJSON instead
evm-hive --config configs/example-eth.yml | cat
```

## Config schema reference

All configuration is in a single YAML file passed via `--config`. The top-level keys are:

### `rpc`

| Field | Type | Default | Description |
|---|---|---|---|
| `url` | string | — | **Required.** HTTP(S) JSON-RPC endpoint URL. |
| `dialTimeoutMs` | int | `10000` | Dial timeout in milliseconds. |

### `transport`

| Field | Type | Default | Description |
|---|---|---|---|
| `sendTimeoutMs` | int | `10000` | Per-`SendTransaction` context deadline in ms. |
| `inflightPerWallet` | int | `1` | Max concurrent in-flight sends per wallet goroutine. |
| `readMaxIdleConnsPerHost` | int | `32` | `MaxIdleConnsPerHost` for the read-RPC HTTP client. |
| `senderMaxIdleConnsPerHost` | int | `256` | `MaxIdleConnsPerHost` for the sender HTTP client. |

### `walletPool`

| Field | Type | Default | Description |
|---|---|---|---|
| `seed` | string | — | BIP-39 mnemonic or raw hex seed. Overridden by `EVM_HIVE_SEED` env var. |
| `size` | int | — | **Required.** Number of wallets to derive. Must be in `[1, 2000]`. |
| `multicallThreshold` | int | `10` | Pool sizes above this use Multicall3; at or below use direct transfers. |

### `funding`

| Field | Type | Default | Description |
|---|---|---|---|
| `masterKeyEnvVar` | string | `EVM_HIVE_MASTER_KEY` | Name of the env var holding the master private key (0x-hex). |
| `nativeValue` | string | — | **Required.** Wei per wallet (decimal integer string). |
| `erc20` | object | omitted | Optional ERC-20 top-up. Sub-fields: `contract` (address), `amount` (decimal string). |
| `multicallAddress` | string | `0xcA11bde05977b3631167028862bE2a173976CA11` | Multicall3 contract address. |
| `maxGasPerBatch` | uint64 | `8000000` | Gas cap per Multicall3 batch tx. Must be `> 21000`. |
| `multicallThreshold` | int | `10` | Same semantics as `walletPool.multicallThreshold` but for the funding phase. |

### `txMode`

| Field | Type | Default | Description |
|---|---|---|---|
| `kind` | string | — | **Required.** One of `eth_transfer`, `erc20_transfer`, `raw_call`, `deploy`. |
| `params` | map | — | Kind-specific parameters (see table below). All values must be strings. |
| `prebuild` | bool | `false` | Pre-sign all transactions before sending. Only valid when `rateMode.kind=count`. |

**`txMode.params` required keys by kind:**

| `kind` | Required keys | Notes |
|---|---|---|
| `eth_transfer` | `to`, `value` | `value` in wei (decimal string). |
| `erc20_transfer` | `contract`, `to`, `amount` | `amount` in token base units (decimal string). |
| `raw_call` | `to`, `data` | `data` is 0x-hex calldata. Optional: `value` (wei), `gas` (gas limit). |
| `deploy` | `bytecode` | `bytecode` is 0x-hex compiled contract bytecode. |

### `rateMode`

| Field | Type | Default | Description |
|---|---|---|---|
| `kind` | string | — | **Required.** One of `duration`, `count`, `targetRps`, `hybrid`. |
| `durationMs` | int | — | Wall-clock run duration in ms. Required for `duration` and `hybrid`. |
| `count` | int | — | Total transactions to send. Required for `count`. |
| `targetRps` | int | — | Target sends per second (token-bucket). Required for `targetRps` and `hybrid`. |

### `readRpcTasks`

A list of read-RPC polling tasks. Each task fires on its own goroutine using a dedicated HTTP client.

| Field | Type | Default | Description |
|---|---|---|---|
| `method` | string | — | **Required.** JSON-RPC method name (e.g. `eth_blockNumber`). |
| `intervalMs` | int | — | **Required.** Polling interval in milliseconds. Must be `> 0`. |
| `args` | map | `{}` | Key-value arguments passed to the RPC call. Values may contain template placeholders. |

### `tui`

| Field | Type | Default | Description |
|---|---|---|---|
| `refreshMs` | int | `500` | TUI / NDJSON refresh interval in ms. |

### `runtime`

| Field | Type | Default | Description |
|---|---|---|---|
| `gracefulDrainSeconds` | int | `5` | Seconds allowed for in-flight txs to drain after stop signal. |

## Env-var overrides

| Env var | Overrides | Description |
|---|---|---|
| `EVM_HIVE_MASTER_KEY` | `funding.masterKeyEnvVar` target | Master private key (0x-hex). **Takes precedence** over the inline `funding.masterKey` YAML field when set and non-empty. |
| `EVM_HIVE_SEED` | `walletPool.seed` | Wallet-pool mnemonic or raw seed. Wins over any YAML value if set. |

**Master key precedence:** env var (`EVM_HIVE_MASTER_KEY` or custom `funding.masterKeyEnvVar`) → inline `funding.masterKey` in YAML → error. The env-var always wins if set, keeping production-leaning ops safe.

## Wallet derivation

Wallets are derived deterministically via BIP-32 HD key derivation at path:

```
m/44'/60'/0'/0/{i}   where i ∈ [0, size-1]
```

The same `seed` always produces the same ordered address list. This is a testable acceptance criterion: `go test ./internal/wallet/... -run TestDeterministicDerivation`.

Override the seed at runtime with `export EVM_HIVE_SEED=<mnemonic>` to avoid committing mnemonics in config files.

## Funding and Multicall3

When `walletPool.size <= funding.multicallThreshold` (default 10), the funding phase sends individual native transfers from the master key — one per wallet, awaiting each receipt.

When `size > multicallThreshold`, evm-hive batches transfers through the canonical **Multicall3** contract (`0xcA11bde05977b3631167028862bE2a173976CA11`) using a greedy batch splitter:

```
batchSize = min(250, gasFit)
```

where:
- `250` is the hard calldata cap (`MulticallBatchCap` constant — never configurable).
- `gasFit` is derived from a one-shot `eth_estimateGas` on a 10-call trial batch, extrapolated against `funding.maxGasPerBatch`.

Each Multicall3 tx is sent serially from the master key (nonce-safe). All receipts must confirm before wallet nonce trackers are initialized.

**Example:** with `maxGasPerBatch` that fits 100 calls and a pool of 250 wallets, the splitter produces 3 batches (100 + 100 + 50), not 1.

## Rate modes

| `kind` | Required fields | Behavior |
|---|---|---|
| `duration` | `durationMs` | Run for `durationMs` ms, then stop. |
| `count` | `count` | Stop after `count` transactions dispatched across all wallets. |
| `targetRps` | `targetRps` | Token-bucket governor holds target RPS; runs until SIGINT. |
| `hybrid` | `targetRps`, `durationMs` | Token-bucket RPS cap **and** wall-clock deadline — whichever fires first stops the run. |

## Read-RPC tasks

Each entry in `readRpcTasks` runs on a dedicated goroutine using a **separate** `rpc.Client` and `http.Client` from the sender path. Read ticks continue firing even when senders are saturated.

### Template placeholders

Use these in `args` values:

| Placeholder | Resolves to |
|---|---|
| `{{latest}}` | The string `"latest"` (current chain head tag). |
| `{{latest-N}}` | Hex block number of `(currentHead - N)`. |
| `{{randomBlockInLastK}}` | A random block number within the last K blocks; RNG is seeded by `walletPool.seed` for reproducibility. |
| `{{fromConfig:KEY}}` | The string value of top-level config key `KEY`. |

**Example:**

```yaml
readRpcTasks:
  - method: eth_blockNumber
    intervalMs: 200
    args: {}

  - method: eth_getBlockByNumber
    intervalMs: 500
    args:
      "0": "{{latest}}"
      "1": "false"

  - method: eth_getLogs
    intervalMs: 1000
    args:
      fromBlock: "{{latest-10}}"
      toBlock: "{{latest}}"
      topics: ""
```

## Output modes

### TTY mode (interactive terminal)

When stdout is a TTY, `evm-hive` renders a live `tview` dashboard refreshed every `tui.refreshMs` ms. The dashboard displays:

- Chain ID and RPC endpoint
- Detected tx type (`eip1559` or `legacy`) with reason
- `sent`, `ok`, `fail` counters
- Current RPS (1 s sliding window)
- Per-method read-RPC call and fail counts

### Non-TTY mode (piped / CI)

When stdout is **not** a TTY (e.g. piped to `cat`, `jq`, or a log collector), the TUI is skipped and one NDJSON line is written per `tui.refreshMs` interval:

```json
{"ts":"2024-01-15T10:00:01.234Z","chainId":31337,"endpoint":"http://127.0.0.1:8545","txType":"eip1559","sent":150,"ok":148,"fail":2,"currentRps":98.4,"readCalls":{"eth_blockNumber":25,"eth_getBlockByNumber":10},"readFails":{}}
```

After all goroutines exit, a final summary line is printed to stdout:

```json
{"event":"final","sent":500,"ok":497,"fail":3,"elapsedMs":5123,"exitReason":"count_reached"}
```

## Graceful stop

Send `SIGINT` (Ctrl+C) or `SIGTERM` to begin graceful shutdown:

1. Root context is cancelled — all wallet goroutines and read-RPC goroutines see `ctx.Done()`.
2. In-flight `SendTransaction` calls have up to `transport.sendTimeoutMs` ms to complete.
3. The runner waits up to `runtime.gracefulDrainSeconds` for all goroutines to exit.
4. TUI is stopped / NDJSON emitter exits.
5. Final summary line is printed to stdout.

**Exit codes:**
- `0` — clean stop (count reached, duration elapsed, or graceful drain completed).
- `2` — drain timeout exceeded (`gracefulDrainSeconds` elapsed with goroutines still running).

## Security warning

The `walletPool.seed` in example configs is the canonical hardhat/anvil test mnemonic — it is public knowledge and controls only test accounts. **Never use a production mnemonic or private key in a config file committed to version control.**

Prefer env-var overrides for all secrets:

```bash
export EVM_HIVE_MASTER_KEY=0x<your-key>
export EVM_HIVE_SEED="your twelve word mnemonic phrase here ..."
evm-hive --config configs/example-eth.yml
```

The `funding.masterKeyEnvVar` field names the env var to read — the key value itself is never stored in YAML.

## Non-AC smoke thresholds

See [`docs/qa-smoke.md`](docs/qa-smoke.md) for QA smoke signal definitions (rate accuracy ±10%, read-RPC interval drift ±5%). These are observational guidelines, not part of the tool's acceptance contract.
