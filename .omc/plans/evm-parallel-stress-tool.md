# Plan: EVM Parallel Stress Tool (`evm-hive`) — v2

**Source Spec:** `.omc/specs/deep-interview-evm-parallel-stress-tool.md` (ambiguity 14%, PASSED)
**Mode:** `plan --consensus --direct` (RALPLAN-DR short)
**Revision:** v2 after Architect (APPROVE_WITH_IMPROVEMENTS, 10 items) + Critic (REVISE, 10 items). All amendments merged.
**Scope gate:** "병렬 요청 발사 + 관찰 창구"만. 지표 산출·분석·SLO 판정은 범위 밖.

## RALPLAN-DR Summary

### Principles
1. **Goroutine-per-wallet for real parallelism.** Serializing on a single nonce defeats the purpose; each wallet has its own nonce lane.
2. **Config-driven, no hardcoded scenarios.** All tx modes / rate models / read-RPC tasks are declared in `config.yml`.
3. **Declarative fanout with hard safety caps.** Multicall3 batch size is the *minimum* of a calldata-cap (250) and a gas-cap (`maxGasPerBatch`).
4. **Observable but not evaluative.** The tool exposes counters; it never asserts "good enough". Any ±% threshold lives in QA smoke docs, never in the tool's acceptance contract.
5. **Graceful stop over crash-stop.** `context.Context` cancellation, per-send timeouts, drain signing/send, then a final summary line — guaranteed even on piped stdout.

### Decision Drivers
1. **D1 — Parallelism correctness:** nonce/race safety with N∈[1, 2000]; no lane can block another's cancellation.
2. **D2 — Config schema stability:** 4 tx modes × 4 rate models × declarative read-RPC tasks compose in one YAML.
3. **D3 — Funding reliability at scale:** fanout for 1000–2000 wallets succeeds deterministically under both calldata and gas caps.

### Viable Options

**Option A — Per-wallet goroutine + central rate governor + bounded transport (RECOMMENDED).**
Each wallet owns a goroutine with its own `nonce`; a `Governor` hands out send permits; between permit and broadcast, a `MaxInflight` semaphore rate-limits the HTTP transport; read-RPC tasks each run on a dedicated client. This is Option A with the Option-B steelman folded in via the in-flight semaphore and the Option-C steelman folded in via opt-in prebuild for `count`-mode static tx.
- Pros: structural nonce ownership; orthogonal rate vs transport control; reads cannot starve under sender saturation.
- Cons: up to 2000 idle goroutines at max pool (well within Go runtime envelope).

**Option B — Shared work queue, stateless senders.**
Rejected: per-wallet nonce ordering forces per-wallet locking anyway, which Option A already gives for free.

**Option C — Pre-signed tx buffer per wallet, fire-only workers.**
Rejected as the global model: incompatible with `duration`/`targetRps` (sign volume unbounded) and with dynamic-arg contract modes. **Partial adoption:** kept as an opt-in `prebuild: true` flag only when `rateMode.kind=count` and `txMode.params` are static — surgical, optional.

**Invalidation rationale:** B duplicates per-wallet locking without parallelism gain; C would sacrifice duration/rps coverage if adopted globally. The surgical folds (semaphore + optional prebuild) keep Option A's structural simplicity while neutralizing the steelmen.

## Requirements Summary

Build a Go CLI (`evm-hive`) that:
1. Loads `config.yml`; env-var overrides for secrets (master key, wallet-pool seed).
2. Dials a single EVM RPC endpoint; auto-detects `chainID`; runs a **1559-capability probe** (`eth_feeHistory`) and pins the tx type for the run.
3. Derives N wallets deterministically via **BIP-32 HD at `m/44'/60'/0'/0/{i}`**.
4. Funds N wallets from a master key via direct transfers (when N ≤ threshold) or Multicall3 chunks bounded by `min(calldata=250, maxGasPerBatch)`; verifies post-funding balances before senders start.
5. Initializes each wallet's `NonceTracker` from `PendingNonceAt` **after** funding receipts confirm.
6. Runs a stress phase: per-wallet goroutine loop `Governor.Acquire → Build → Sign → Semaphore.Acquire → SendTransaction (ctx-timeout) → Release`.
7. Concurrently runs a read-RPC phase on a **separate `rpc.Client`** (own `http.Client`, own `MaxIdleConnsPerHost`), one goroutine per `readRpcTasks[]` item, each firing at `intervalMs`.
8. Renders a console TUI (`rivo/tview`) when stdout is a TTY; otherwise emits NDJSON status lines to stdout at `refreshMs`. Final summary always prints to stdout after writer flush.
9. On `ctx.Cancel` / end condition, drains within `gracefulDrainSeconds` (default 5), then exits.

## Acceptance Criteria (all testable and observable — no evaluative thresholds)

- [ ] `go build ./cmd/evm-hive` produces a single binary; `go vet ./...` is clean.
- [ ] `evm-hive --config config.yml` starts the tool; `--help` prints usage.
- [ ] Tool dials RPC, logs resolved `chainID`, runs `eth_feeHistory` probe, and logs `txType ∈ {eip1559, legacy}` with the reason string.
- [ ] N wallets (1 ≤ N ≤ 2000) derived via BIP-32 `m/44'/60'/0'/0/{i}` from `cfg.walletPool.seed`; re-running with the same seed produces the identical address list (deterministic derivation is an AC, verified by unit test).
- [ ] Funding phase uses direct transfer when `N ≤ cfg.funding.multicallThreshold` (default 10) and Multicall3 otherwise; each Multicall3 tx carries ≤ `min(250, maxGasPerBatch-fit)` calls.
- [ ] Funding batch splitter honors both caps: for a synthetic `maxGasPerBatch` that fits 100 calls, a pool of 250 produces 3 batches, not 1.
- [ ] Post-funding, `BalanceAt` sweep confirms every wallet ≥ configured value; any shortfall aborts the run with a clear error.
- [ ] `NonceTracker` is initialized **after** funding receipts confirm (ordering enforced by the runner; covered by a wiring test).
- [ ] All 4 tx modes dispatch via config switch only (no code change): `txMode.kind ∈ {eth_transfer, erc20_transfer, raw_call, deploy}`.
- [ ] Each wallet goroutine's nonce is monotonically increasing and never reused within a run (unit test with `-race`).
- [ ] Rate model switch honors each kind: `duration`, `count`, `targetRps`, `hybrid`. Governor contract: on `ctx.Cancel`, `Acquire` returns `ctx.Err()` within one scheduler slice.
- [ ] Each `SendTransaction` is wrapped in `context.WithTimeout(ctx, cfg.transport.sendTimeout)` (default 10 s); a per-wallet in-flight semaphore (`cfg.transport.inflightPerWallet`, default 1) bounds concurrent broadcasts.
- [ ] 1559→legacy downgrade is **only** triggered by `eth_feeHistory` preflight failure OR a pre-declared error-string allowlist (`transaction type not supported`, `invalid transaction type`); transport errors (timeout / HTTP 5xx) do **not** downgrade.
- [ ] Read-RPC scheduler uses a **dedicated** `*ethclient.Client` with its own `http.Client` (independent `MaxIdleConnsPerHost`); read goroutines continue firing while senders saturate (covered by an integration test).
- [ ] Template placeholders resolve: `{{latest}}`, `{{latest-N}}`, `{{randomBlockInLastK}}` (uses a seeded RNG keyed by `cfg.walletPool.seed` — reproducibility AC), `{{fromConfig:key}}`.
- [ ] When stdout `isatty`: tview TUI runs and displays live counters (chainID, endpoint, txType, sent, ok, fail, currentRps, readCalls by method), refresh at `cfg.tui.refreshMs` (default 500 ms).
- [ ] When stdout is **not** a TTY: tview is skipped; one NDJSON line per `refreshMs` is written to stdout with the same fields; final summary prints after all writers flush.
- [ ] `Ctrl+C` / `SIGTERM` cancels the root context; all goroutines exit within `gracefulDrainSeconds` (default 5); exit status reflects graceful shutdown (0) vs timeout drain (2).
- [ ] Config validation rejects unknown `kind`, `size` out of [1, 2000], incoherent rate-mode fields, missing required params per tx kind, and `maxGasPerBatch <= 21000`.
- [ ] `go.mod` pins `go-ethereum`, `rivo/tview`, `tcell/v2`, `gopkg.in/yaml.v3` to fixed versions (no `latest`).
- [ ] `configs/example-eth.yml`, `configs/example-erc20.yml`, `configs/example-rawcall.yml`, `configs/example-deploy.yml` ship fully populated (not commented-out) for each tx mode.

## Implementation Steps

### Step 1 — Repo scaffold and dependency pinning
- `go mod init github.com/danal/evm-hive`.
- Directory layout: `cmd/evm-hive/`, `internal/{config,wallet,funding,sender,rate,readrpc,tui,runner,transport}/`.
- Pin deps in `go.mod` (fixed minor versions, not `latest`): `go-ethereum`, `btcsuite/btcd/btcutil/hdkeychain` (transitive OK), `rivo/tview`, `gdamore/tcell/v2`, `gopkg.in/yaml.v3`, `mattn/go-isatty`.
- `.golangci.yml` with `govet`, `staticcheck`, `errcheck`.

### Step 2 — Config schema (`internal/config`)
- `Config` root with sub-structs:
  - `RPC{URL, DialTimeoutMs}`
  - `Transport{SendTimeoutMs (default 10000), InflightPerWallet (default 1), ReadMaxIdleConnsPerHost (default 32), SenderMaxIdleConnsPerHost (default 256)}`
  - `WalletPool{Seed, Size, MulticallThreshold}`
  - `Funding{MasterKeyEnvVar, NativeValue, ERC20 (optional), MulticallAddress, MaxGasPerBatch (default 8_000_000), CalldataBatchCap = 250 const}`
  - `TxMode{Kind, Params map[string]any, Prebuild bool (only with rateMode.kind=count)}`
  - `RateMode{Kind, DurationMs, Count, TargetRps}`
  - `ReadRpcTasks []ReadRpcTask{Method, IntervalMs, Args map[string]any}`
  - `TUI{RefreshMs (default 500)}`
  - `Runtime{GracefulDrainSeconds (default 5)}`
- Env-var overrides: `EVM_HIVE_MASTER_KEY`, `EVM_HIVE_SEED` (cleartext in YAML is tolerated but documented as test-only; env-var wins if set).
- `LoadFromFile(path) (*Config, error)` using `yaml.v3`; strict validation including `maxGasPerBatch > 21000` and coherent rate-mode fields.

### Step 3 — Wallet pool (`internal/wallet`)
- HD derivation fixed at `m/44'/60'/0'/0/{i}` via `go-ethereum/accounts/hdwallet` or `btcutil/hdkeychain`.
- `Wallet{Address, PrivKey, NonceTracker}`.
- `NonceTracker` — `sync.Mutex` + uint64; `Init(ctx, client) error` calls `PendingNonceAt`; `Next() uint64`.
- **Ordering invariant:** `Init` is called by the runner *after* funding receipts confirm (Step 11 wiring test enforces this).

### Step 4 — Funding (`internal/funding`)
- `Fund(ctx, cfg, pool, rpc) error`:
  - If `N ≤ MulticallThreshold`: N individual transfers, await receipts.
  - Else: greedy split — `batchSize = min(250, gasFit)` where `gasFit` is computed from a one-shot `eth_estimateGas` on a 10-call trial batch extrapolated against `MaxGasPerBatch`.
  - Build `aggregateValue` calldata for Multicall3 `0xcA11bde05977b3631167028862bE2a173976CA11`.
  - Send one funding tx per batch serially from master (nonce-safe), await all receipts.
- `verifyBalances(ctx, pool, expected)` — abort run on shortfall.
- Unit tests cover boundaries: 250 → 1 batch, 251 → 2, 500 → 2, 501 → 3, and a synthetic `gasFit=100` → 250 wallets → 3 batches.

### Step 5 — Rate governor (`internal/rate`)
- Interface `Governor { Acquire(ctx) error; Done(ctx); ShouldStop() bool }`.
- `durationGovernor`, `countGovernor`, `rpsGovernor` (token-bucket via `golang.org/x/time/rate`), `hybridGovernor` (rps + duration).
- `NewFromConfig(cfg.RateMode) (Governor, error)`.

### Step 6 — 1559-capability probe + tx builders (`internal/sender`)
- On dial, `Probe1559(ctx, rpc) (txType, reason string, err error)`:
  - Call `eth_feeHistory(1, "latest", nil)`; on `method not found` or error-string match → legacy.
  - On success → 1559.
  - Log `txType` and `reason` once; pin for run.
- `TxBuilder` interface with implementations per kind; signer uses `types.LatestSignerForChainID` in both modes.
- **No first-send-error downgrade.** Transport errors are recorded as FailTotal; they do not mutate txType.

### Step 7 — Sender loop (`internal/sender`)
- Per-wallet goroutine:
  ```
  for {
    if err := gov.Acquire(ctx); err != nil { break }
    tx := builder.Build(...); signed := wallet.Sign(tx)
    sem.Acquire()
    sendCtx, cancel := context.WithTimeout(ctx, cfg.Transport.SendTimeoutMs)
    err := rpc.SendTransaction(sendCtx, signed)
    cancel(); sem.Release()
    metrics.Record(err)
  }
  ```
- `sem` = per-wallet `chan struct{}` of capacity `InflightPerWallet`.
- Unit test: cancel ctx during a blocked send — wallet goroutine exits within one scheduler slice after timeout fires.

### Step 8 — Read-RPC scheduler (`internal/readrpc`)
- **Dedicated** `rpc.Client` with its own `*http.Client` using `cfg.Transport.ReadMaxIdleConnsPerHost`.
- `ArgsResolver` with templates: `{{latest}}`, `{{latest-N}}`, `{{randomBlockInLastK}}` (seeded `rand.New(rand.NewSource(hash(cfg.walletPool.seed)))`), `{{fromConfig:key}}`, literal.
- Per task: `time.NewTicker(intervalMs)`; on tick resolve args and `rpc.CallContext(ctx, &raw, method, args...)`; record success/fail counter per method.
- Integration test with saturated senders confirms read ticks still fire (counter monotonically increases during a 10 s synthetic run).

### Step 9 — Metrics bus (`internal/runner/metrics.go`)
- Atomic counters: `SentTotal`, `OkTotal`, `FailTotal`, `ReadCalls[method]`, `ReadFails[method]`.
- Sliding 1 s RPS window (ring buffer of 10 × 100 ms buckets).
- `Snapshot()` returns an immutable copy for the TUI renderer.

### Step 10 — Output layer (`internal/tui`)
- On start: `isatty.IsTerminal(os.Stdout.Fd())` decides mode.
- **TTY mode:** `tview` app with header / send counters / read-rpc table; refresh via `app.QueueUpdateDraw` reading `metrics.Snapshot()`.
- **Non-TTY mode:** no tview; goroutine emits one NDJSON line per `refreshMs` via `json.NewEncoder(os.Stdout)`; final summary printed after writer flush.
- Shutdown ordering: `runner` cancels ctx → TUI goroutine exits (tty: `app.Stop()`; non-tty: loop returns) → `fmt.Fprintln(os.Stdout, finalSummary)` AFTER tui exit confirmed.

### Step 11 — Runner & wiring (`internal/runner`)
- `Run(ctx, cfg) error` explicit ordering (wiring test enforces order):
  1. `dial(rpc)` → client + readClient (separate HTTP clients).
  2. `chainID := client.ChainID()`.
  3. `txType := Probe1559(client)`.
  4. `pool := wallet.Generate(seed, size)` (deterministic).
  5. `funding.Fund(master, pool)` + `verifyBalances`.
  6. `for w in pool: w.NonceTracker.Init(client)` — **after step 5**.
  7. Start read-RPC goroutines on `readClient`.
  8. Start TUI / NDJSON emitter.
  9. Start sender goroutines on `client` using builder + governor + semaphore.
  10. Wait for `gov.ShouldStop()` or `ctx.Done()`.
  11. Drain within `GracefulDrainSeconds`.
  12. Stop TUI, flush, print final summary, return.
- `main.go`: `signal.NotifyContext` on `SIGINT`/`SIGTERM`.

### Step 12 — Tests
- `internal/wallet`: deterministic derivation test (seed → address list golden), nonce tracker concurrency with `-race`.
- `internal/rate`: each governor honors `ShouldStop` semantics; cancel-during-acquire exits within one slice.
- `internal/funding`: Multicall3 batcher boundary tests (counts at 250/251/500/501 + synthetic gas-fit scenario); `verifyBalances` shortfall aborts.
- `internal/sender`: send-timeout unit test (fake rpc that blocks); in-flight semaphore contention test.
- `internal/readrpc`: template resolver golden tests; seeded-RNG reproducibility test.
- `internal/tui`: non-TTY mode emits valid NDJSON lines; TTY mode teardown ordering.
- `internal/runner`: wiring test asserts nonce init happens after funding receipts.
- Integration (`//go:build integration`): spawn `anvil` via `exec.Cmd`, run N=8 count=200 eth_transfer + 1 read-rpc (`eth_blockNumber` @ 200 ms), assert `ok ≥ 190` and read counter ≥ 40. **Labeled as smoke, not a contract AC.**

### Step 13 — Example configs + README + security note
- `configs/example-eth.yml`, `example-erc20.yml`, `example-rawcall.yml`, `example-deploy.yml` — fully populated, commented inline.
- `README.md` with: usage, config schema reference, env-var override table, BIP-32 derivation note, Multicall3 threshold rationale, **security warning** ("master key and seed are test-only material; never use production keys"), non-TTY NDJSON schema doc.

## Risks and Mitigations

| # | Risk | Likelihood | Impact | Mitigation |
|---|------|-----------:|-------:|------------|
| R1 | Nonce races (replacement underpriced / nonce too low) | Med | High | Per-wallet `NonceTracker` with mutex; `Init` after funding receipts; `-race` unit test. |
| R2 | Multicall3 calldata or gas exceeds node limit | Low | High | `batchSize = min(250, gasFit)`; `maxGasPerBatch` config; boundary tests. |
| R3 | RPC stalls cause goroutines to pile on `SendTransaction` | Med | High | `sendTimeout` per call + per-wallet in-flight semaphore; stall test asserts ctx-cancel drains within `gracefulDrainSeconds`. |
| R4 | 1559 wrongly downgraded to legacy on a transient error | Low | Med | `eth_feeHistory` preflight probe + error-string allowlist only; transport errors do not downgrade. |
| R5 | Read-RPC starves under sender saturation | Med | Med | Dedicated read `rpc.Client` / `http.Client`; integration test under saturation. |
| R6 | Master funding tx fails | Med | High | Pre-flight master balance check; single retry on `nonce too low`; abort otherwise with actionable error. |
| R7 | Non-TTY stdout loses TUI output | Med | Low | `isatty` detection; NDJSON fallback; final summary via `fmt.Fprintln` after writer flush. |
| R8 | User misconfigures rate/tx mode | Med | Low | Strict `LoadFromFile` validation; reject with field path + expected values. |
| R9 | Master key / seed leakage via config in repo | Med | High | Env-var overrides `EVM_HIVE_MASTER_KEY` / `EVM_HIVE_SEED`; README security note; example configs use obvious placeholder values. |
| R10 | TUI counter races under high RPS | Low | Low | Atomic counters; `Snapshot()` returns immutable copy for renderer. |

## Verification Steps

1. **Build & lint:** `go build ./... && go vet ./... && golangci-lint run` — zero errors.
2. **Unit tests:** `go test ./... -race` — all green.
3. **Integration smoke (tagged):** `go test -tags integration ./... -run TestAnvilSmoke` — spins up local `anvil`, runs a 10 s N=8 eth_transfer + `eth_blockNumber@200ms` read, asserts `ok ≥ 190`, read counter ≥ 40, process exits < 60 s.
4. **Config matrix spot-checks (manual):** run each of `configs/example-*.yml` with `count=50`; confirm each tx mode executes and the logged tx kind matches; cycle through 4 rate modes, confirm stop condition matches.
5. **Funding batcher boundary (unit):** `TestMulticallBatchBoundary` asserts 250→1, 251→2, 500→2, 501→3, and synthetic `gasFit=100, N=250 → 3 batches`.
6. **Graceful stop (unit + integration):** send SIGINT during run; all goroutines exit within `gracefulDrainSeconds`; `go test -race -run TestGracefulStop`.
7. **Non-TTY mode:** `evm-hive --config configs/example-eth.yml | cat` emits valid NDJSON per refresh tick + final summary line after process exit.
8. **(QA smoke, NOT a contract AC):** on local anvil, at `targetRps=100 / duration=10s`, achieved RPS is within ±10% and `eth_blockNumber @ 200ms` ticks within ±5% drift — recorded in `docs/qa-smoke.md` with pinned environment, sample size, and window.

## ADR

- **Decision:** Option A — per-wallet goroutine lanes + central rate governor + bounded transport (in-flight semaphore per wallet) + dedicated read-RPC client + optional prebuild only for `count`-mode static tx.
- **Drivers:** D1 nonce/race safety up to N=2000; D2 config schema orthogonality across 4×4×N; D3 reliable Multicall3 fanout under both calldata and gas caps.
- **Alternatives considered:**
  - Option B (shared queue, stateless senders) — rejected: reintroduces per-wallet locking without parallelism gain.
  - Option C (pre-signed tx buffer) globally — rejected: incompatible with `duration`/`targetRps` and dynamic contract args. **Partial adoption** as opt-in `prebuild: true` flag retained for `count`-mode static tx only.
- **Why chosen:** Option A makes nonce ownership structural and the governor interface cleanly decouples rate model from tx mode, so 4×4 tx-mode × rate-mode is a Cartesian product of small orthogonal components. The in-flight semaphore and dedicated read client neutralize both steelmen without an option switch.
- **Consequences:**
  - (+) Clean unit-testability per component; per-risk targeted tests.
  - (+) Adding a 5th tx/rate mode = one struct each.
  - (−) Up to 2000 idle goroutines at max (acceptable; Go runtime envelope).
  - (−) Must preserve wiring order under changes (runner wiring test enforces).
  - (−) Two HTTP clients (sender / read) doubles dial cost at startup (small, one-time).
- **Follow-ups (explicitly out of scope):**
  - Metrics export (Prometheus/OTel).
  - Runtime top-up of depleted wallets.
  - Multi-endpoint load-balanced target / multi-chain runs.
  - Built-in ±% smoke thresholds promoted into the tool's contract (would violate P4).

## Changelog
- **v1 (draft)** — initial Planner pass, Option A without transport bounds, calldata-only Multicall3 cap, first-send-error 1559 downgrade, evaluative ±% in ACs, shared read/sender HTTP client.
- **v2 (this file)** — merged all 10 Architect and 10 Critic amendments:
  1. Added `Transport{SendTimeoutMs, InflightPerWallet, ReadMaxIdleConnsPerHost, SenderMaxIdleConnsPerHost}` and wrapped each `SendTransaction` accordingly (addresses A#1 / C#1).
  2. Replaced first-send-error heuristic with `eth_feeHistory` preflight + error-string allowlist; transport errors do not downgrade (A#2 / C#2).
  3. Removed `±10% RPS` / `±5% jitter` from ACs; relocated to `docs/qa-smoke.md` with pinned environment (A#3 / C#3) — restores P4 compliance.
  4. Added `maxGasPerBatch` + gas-aware batch splitter; boundary test extended (A#4 / C#4).
  5. Dedicated `rpc.Client` / `http.Client` for read lane; saturation integration test (A#5 / C#5).
  6. Committed to BIP-32 `m/44'/60'/0'/0/{i}`; determinism is a testable AC (A#6 / C#6).
  7. Non-TTY path: skip tview, emit NDJSON, final summary after writer flush (A#7 / C#7).
  8. Wiring order explicit: fund → wait receipts → init nonce trackers → start reads → start senders (A#8 / C#8).
  9. `{{randomBlockInLastK}}` uses seeded RNG keyed by `cfg.walletPool.seed`; reproducibility test (A#9 / C#9).
  10. `go.mod` deps pinned; 4 fully-populated example configs (A#10 / C#10).
