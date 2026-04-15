# QA Smoke Thresholds

> **These are QA smoke signals, not part of the tool's acceptance contract
> (Plan Principle 4 — observable, not evaluative).**
>
> The tool exposes counters; it never asserts "good enough." Any ±% threshold
> lives here in QA docs, never in the tool's acceptance contract.

---

## Environment

- **RPC target:** local `anvil` (default port 8545, `--block-time 0` for instant mining)
- **OS / machine class:** commodity dev machine (4-core / 16 GB RAM); results will differ on CI runners or production nodes
- **Go version:** 1.24+
- **evm-hive build:** `go build ./cmd/evm-hive`

---

## Scenario A — Rate accuracy (targetRps mode)

| Parameter | Value |
|---|---|
| `rateMode.kind` | `targetRps` |
| `rateMode.targetRps` | 100 |
| `rateMode.durationMs` | 10 000 (10 s) — run as `hybrid` for this test |
| `walletPool.size` | 20 |
| `txMode.kind` | `eth_transfer` |
| Measurement window | Full 10 s run, starting after a 1 s warm-up |
| Sample size | 1 run; repeat 3× if first result is marginal |

**Smoke signal:** achieved RPS (computed from `okTotal / elapsed`) is within **±10%** of the target (90–110 RPS).

This is a rough sanity check that the token-bucket governor is wired up and firing. It is **not** a latency SLO or a capacity contract. Results on slow machines, heavily loaded CI, or against remote RPCs may legitimately fall outside this range.

---

## Scenario B — Read-RPC interval drift

| Parameter | Value |
|---|---|
| Read task | `eth_blockNumber` at `intervalMs: 200` |
| Run duration | 10 s (50 expected ticks) |
| Measurement | `readCalls["eth_blockNumber"]` counter from final NDJSON summary line |
| Expected ticks | ~50 (10 000 ms / 200 ms) |
| Sample size | 1 run; repeat 3× if first result is marginal |

**Smoke signal:** actual tick count is within **±5%** of expected (48–53 ticks).

Drift is measured as `|actual - expected| / expected`. A single-goroutine `time.NewTicker` at 200 ms on an unloaded local machine should easily stay within this band. Under heavy sender saturation the dedicated read-RPC client keeps the read path independent, but OS scheduler jitter on a loaded CI runner may push drift above ±5% occasionally — that is acceptable and expected.

---

## Notes

- Neither scenario is wired into `go test` assertions. Record results manually in a QA run log.
- If you want to automate, use the `//go:build integration` test in `internal/runner` which runs a similar scenario against a live `anvil` process and checks `ok >= 190` over `count=200` — but that test asserts correctness (sent >= threshold), not RPS accuracy.
- Re-run each scenario at least 3× and report the median to reduce OS scheduler noise.
- On WSL2 or Docker, timer resolution is coarser; ±10% band for scenario B is more appropriate than ±5%.
