<div align="center">

# `evm-hive`

### parallel EVM transaction stress tool with a live dashboard

*one binary · single or multi wallet · bubbletea TUI · NDJSON tx logs · zero telemetry*

[![go](https://img.shields.io/badge/go-1.24+-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![license](https://img.shields.io/badge/license-MIT-blue.svg?style=for-the-badge)](./LICENSE)
[![tui](https://img.shields.io/badge/TUI-bubbletea-FF75B7?style=for-the-badge)](https://github.com/charmbracelet/bubbletea)

```sh
go install github.com/danal/evm-hive/cmd/evm-hive@latest
```

</div>

---

## 🎬 See it

```
 ⬡ evm-hive multi
────────────────────────────────────────────────────────────
 Endpoint ws://127.0.0.1:8546 │ Chain 1337 (local)
 TxType   legacy (override)   │ Receipt on (30s timeout, 3s poll)
 Mode     count=30 per wallet
 wallets(5)  0xdD62..F50D, 0xfA3A..2813, 0x3664..8074, ...
────────────────────────────────────────────────────────────

── Progress ────────────────────────────────────────────────
 0xdD62..F50D (8/30) ████████░░░░░░░░░░░░░░░ 1.2s │ 1.8s │ 45.0s
 0xfA3A..2813 (8/30) ████████░░░░░░░░░░░░░░░ 0.9s │ 1.7s │ 42.5s
   ...

── Stats ───────────────────────────────────────────────────
 RPS now 12.5 │ avg 10.0 │ peak 15.0
 TX  sent 40 │ ok 38 │ fail 2 │ success 95.00%

── Chain ───────────────────────────────────────────────────
 Block #42 (2.0s) │ BaseFee 1.00 gwei │ Tip 1.50 gwei │ GasPrice 2.00 gwei

── Latency ─────────────────────────────────────────────────
 p50 120ms │ p95 400ms │ max 900ms │ 38 samples

── Events ──────────────────────────────────────────────────
 10:38:18 ⚠  0xfA3A..2813 send timeout
 10:38:24 ✗  0x3664..8074 receipt status=0

────────────────────────────────────────────────────────────
 Elapsed 9.0s │ ETA 4m 21s
```

---

## Why `evm-hive`?

<table>
<tr>
<td width="33%" valign="top">

### ⚡ Built for load

Per-wallet goroutines, token-bucket rate governor, in-flight semaphore. Hit a target RPS, a fixed count, a duration, or just one every N seconds.

</td>
<td width="33%" valign="top">

### 📊 Dashboard that tells you why

RPS now/avg/peak · success% with threshold colors · p50/p95/max latency · chain block/baseFee/gas · recent events feed (send timeout, receipt fail, nonce rollback).

</td>
<td width="33%" valign="top">

### 🛡 Safe defaults

Starts from confirmed nonce (no pending-mempool drift). Stops the loop on receipt timeout instead of cascading stuck txs. `-logs` writes every tx to NDJSON for post-hoc analysis.

</td>
</tr>
</table>

---

## 30-second tour

```sh
# Multi-wallet: 5 wallets × 30 txs
./evm-hive multi -config config.yml

# Single-wallet: one master key, run count/duration/interval/targetRps
./evm-hive single -config config.yml

# Fund N derived wallets from a master key (Multicall3-batched)
./evm-hive sponsor -config config.yml

# Generate test private keys (writes to account/privatekey)
./evm-hive gw -n 10

# Log every tx to logs/multi_<timestamp>.jsonl
./evm-hive multi -logs
```

---

## Five rate modes

| `kind` | Required | Behavior |
|---|---|---|
| `count` | `count` | Stop after N txs per wallet |
| `duration` | `durationMs` | Run for D ms then stop |
| `targetRps` | `targetRps` | Hold R RPS per wallet until Ctrl+C |
| `hybrid` | `targetRps` + `durationMs` | R RPS for D ms |
| `interval` | `intervalMs` | Fire one tx every N ms (waits for receipt/send) |

---

## Install

### From source

```sh
git clone https://github.com/imelon2/evm-hive
cd evm-hive
go build -o evm-hive ./cmd/evm-hive/
```

### From Go toolchain

```sh
go install github.com/danal/evm-hive/cmd/evm-hive@latest
```

### First-time setup

```sh
# 1. Start a local anvil node
anvil

# 2. Copy the example config and edit
cp config.example.yml config.yml

# 3. Set your master key via env (recommended; never commit secrets)
export EVM_HIVE_MASTER_KEY=0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80

# 4. Run
./evm-hive single -config config.yml
```

---

## Flags

<details>
<summary><b>All subcommand flags</b></summary>

| Flag | Subcommand | Description |
|---|---|---|
| `-config <path>` | all | YAML config path (default `config.yml`) |
| `-logs` | `single`, `multi` | Write per-tx NDJSON to `logs/<mode>_<timestamp>.jsonl` |
| `-n <int>` | `gw` | Number of private keys to generate |

Run `./evm-hive <subcmd> --help` for the current list.

</details>

<details>
<summary><b>Environment variables</b></summary>

| Var | Overrides | Note |
|---|---|---|
| `EVM_HIVE_MASTER_KEY` | `sponsor.masterKey` | Takes precedence over YAML; keep prod keys out of config |
| `EVM_HIVE_SEED` | `walletPool.seed` | Wallet-pool mnemonic |

</details>

---

## Exit summary

Every run ends with a color-coded summary:

```
────────────────────────────────────────────────────────────
 ⬡ Summary — completed
────────────────────────────────────────────────────────────
 Mode    multi (5 wallets) │ Elapsed 40.0s
 TX      sent 150 │ ok 148 │ fail 2 │ success 98.67%
 RPS     avg 3.75 │ peak 4.80
 Latency p50 1.6s │ p95 2.0s │ max 3.1s │ 148 samples
 Chain   #799 (age=18ms)
────────────────────────────────────────────────────────────
```

Reason variants: `completed` · `interrupted` (Ctrl+C) · `receipt-timeout` · `drain-timeout`.

---

## TX log format (`-logs`)

Each line is one JSON object, one tx:

```json
{"ts":"2026-04-16T10:38:17.123+09:00","wallet":"0xdD62..F50D","txHash":"0xabc...","status":"ok","latencyMs":1234,"nonce":42}
```

Statuses: `ok` · `fail` · `timeout`. Analyze with `jq`, `pandas`, DuckDB, anything.

---

## Docs

| Topic | Link |
|---|---|
| **Config reference** (all `config.yml` fields) | [docs/config-ko.md](docs/config-ko.md) |
| **TUI output guide** (dashboard sections line-by-line) | [docs/tui-output-ko.md](docs/tui-output-ko.md) |
| **QA smoke thresholds** | [docs/qa-smoke.md](docs/qa-smoke.md) |

---

## How it stays small

- **Go**, single static binary, ~15 MB. No config daemon, no telemetry, no metrics endpoints.
- **bubbletea + lipgloss** for the dashboard — no ncurses.
- **Per-wallet goroutines** with a shared rate governor. Chain head + gas hints refresh every 2 s.
- **Confirmed-nonce init** and **stop-on-receipt-timeout** keep public-testnet runs from cascading into stuck mempools.
- **NDJSON** logs for post-hoc analysis — no database, no cluster.

---

## Roadmap

- [ ] Event feed persistence (full run → `logs/<mode>_<timestamp>.events.jsonl`)
- [ ] Keyboard navigation (scroll per-wallet rows, pause/resume)
- [ ] Latency histogram export (HDR format for long runs)
- [ ] Multi-endpoint fan-out
- [ ] Grafana-friendly Prometheus exporter (opt-in)

---

<div align="center">

**MIT** · built for internal EVM stress testing · contributions welcome

</div>
