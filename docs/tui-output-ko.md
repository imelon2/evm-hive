# evm-hive TUI 출력 가이드 (한국어)

`./evm-hive single` 또는 `./evm-hive multi` 실행 시 콘솔에 표시되는 모든 항목을 설명합니다.

---

## 1. 시작 헤더 (정적, 1회 출력)

```
 ⬡ evm-hive multi
────────────────────────────────────────────────────────────
 Endpoint ws://127.0.0.1:8546 │ Chain 1337 (local)
 TxType   legacy (override)   │ Receipt on (30000ms timeout, 3000ms poll)
 Mode     count=30 per wallet
 wallets(5)  0xdD62..F50D, 0xfA3A..2813, ...
────────────────────────────────────────────────────────────
```

| 항목 | 설명 |
|------|------|
| **Endpoint** | 연결된 RPC 엔드포인트 URL |
| **Chain** | chainID + 네트워크 이름 (mainnet, sepolia, anvil, local, holesky 등) |
| **TxType** | 트랜잭션 타입. `legacy` 또는 `eip1559`. `(auto)` = 프로브 결과, `(override)` = config의 `params.txType`으로 강제 지정 |
| **Receipt** | `on` = 각 tx마다 receipt 수신까지 대기 (timeout/poll 표시), `off` = send 즉시 ok 처리 |
| **Mode** | rateMode 요약 (`count=30`, `interval=1s`, `targetRps=100 for 30s` 등). multi면 `per wallet` 접미 |
| **wallets** | 사용 중인 지갑의 short address 목록. 6개 초과 시 앞3 + ... + 뒤3 |

---

## 2. 실시간 대시보드 (동적, 주기적 갱신)

bubbletea 기반으로 매 `progressRefreshMs` (기본 100ms)마다 갱신됩니다. 비-TTY 환경에서는 비활성화.

### ── Progress ──

**Single 모드:**
```
 0xdD62..F50D (5/30) ████████░░░░░░░░░░░░░░ 1.2s │ 1.8s │ 45.0s │
```

**Multi 모드:**
```
 0xdD62..F50D (5/30) ████████░░░░░░░░░░░░░░ 1.2s │ 1.8s │ 45.0s │
 0xfA3A..2813 (5/30) ████████░░░░░░░░░░░░░░ 0.8s │ 1.7s │ 42.5s │
    ...
 0xfeb3..2448 (5/30) ████████░░░░░░░░░░░░░░ 0.9s │ 1.8s │ 45.0s │
```

| 항목 | 설명 |
|------|------|
| **주소** | 지갑 short address (`0x1234..5678`) |
| **(5/30)** | 진행률. `(보낸 건수/전체 목표)`. `count` 모드에서는 tx 수, `duration` 모드에서는 `(경과/전체시간)`. `targetRps`·`interval` 모드에서는 `(보낸 건수)` (목표 없음) |
| **████░░░░** | 진행 바. 초록(완료) + 회색(남은 부분). 목표 없으면 채워지지 않음 |
| **1.2s** | 현재 진행 중인 tx의 경과 시간 (send 후 아직 완료 안 된 건). 완료되면 0으로 리셋 |
| **1.8s** | 지갑별 평균 소요 시간 (`elapsed / sent`). 한 건도 안 보냈으면 `—` |
| **45.0s** | 예상 남은 시간 (ETA). count 모드: `남은 건수 × 평균`. duration 모드: `전체시간 - 경과`. 목표 없으면 `—` |

> Multi 모드에서 6개 이상의 지갑이 있으면 상위 3개 + `...` + 하위 3개만 표시됩니다.

### ── Stats ──

```
 RPS now 12.5 │ avg 10.0 │ peak 15.0
 TX  ok 45 │ fail 5 │ success 90.00%
```

| 항목 | 설명 |
|------|------|
| **RPS now** | 최근 1초 슬라이딩 윈도우 기반 초당 전송 건수 |
| **RPS avg** | 시작부터 현재까지의 누적 평균 RPS (`sent / elapsed`) |
| **RPS peak** | 관측된 RPS now의 최대값 (실행 중 가장 빠른 순간) |
| **ok** | 성공한 tx 수. 초록색 표시 |
| **fail** | 실패한 tx 수 (send 에러, receipt timeout, receipt status=0 포함). 0이면 dim, >0이면 빨간색 |
| **success** | 성공률 `ok / (ok + fail) × 100`. ≥95% 초록, ≥80% 노랑, <80% 빨강. tx 완료 전이면 `--.--%` |

### ── Chain ──

```
 Block #42 (2.0s) │ BaseFee 1.00 gwei │ Tip 1.50 gwei │ GasPrice 2.00 gwei
```

head refresher가 최초 fetch를 완료한 후부터 표시됩니다.

| 항목 | 설명 |
|------|------|
| **Block #42** | 노드의 최신 블록 번호 (`eth_blockNumber`) |
| **(2.0s)** | 마지막 fetch로부터 경과 시간 (head refresher 주기=2초이므로 보통 0~2초) |
| **BaseFee** | EIP-1559 블록의 기본 수수료 (gwei). legacy 체인이면 `n/a` |
| **Tip** | `eth_maxPriorityFeePerGas` 결과 — validator 우선순위 수수료 (gwei) |
| **GasPrice** | `eth_gasPrice` 결과 — legacy 가스 가격 (gwei) |

### ── Latency ──

```
 p50 120.0ms │ p95 400.0ms │ max 900.0ms │ 42 samples
```

데이터 수집 전에는 `p50 — │ p95 — │ max — │ waiting...`으로 표시됩니다.

| 항목 | 설명 |
|------|------|
| **p50** | 전체 샘플의 50%가 이 시간 이하 (중앙값) |
| **p95** | 95%가 이 시간 이하 |
| **max** | 가장 오래 걸린 1건 |
| **samples** | 수집된 성공 tx 수 (최대 1000개 유지, FIFO) |

**측정 구간:**
- `waitForReceipt: true` → send 직전 ~ receipt 수신 완료 (네트워크 전송 + 블록 포함 + 확인)
- `waitForReceipt: false` → send 직전 ~ RPC 응답 반환 (노드까지의 왕복)
- 실패한 tx는 기록하지 않음

### ── Events ──

```
 10:38:16 ⚠ w0 send timeout
 10:38:18 ✗ w0 receipt status=0
```

최근 최대 5건을 시간순(오래된 것→최신)으로 표시합니다.

| 아이콘 | 심각도 | 발생 시점 |
|--------|--------|----------|
| **✗** (빨강) | ERR | send 실패, receipt status=0 |
| **⚠** (노랑) | WARN | send timeout, receipt timeout, nonce rollback |
| **·** (회색) | INFO | 기타 정보 |

### ── Elapsed / ETA ──

```
 Elapsed 9.0s │ ETA 4m 21s
```

| 항목 | 설명 |
|------|------|
| **Elapsed** | 실행 시작부터 현재까지 경과 시간 |
| **ETA** | 완료 예상 남은 시간. count 모드: `남은 tx × 평균`. duration 모드: `전체시간 - 경과`. 목표 없는 모드(`targetRps`·`interval`): `n/a` |

---

## 3. 종료 요약 (Summary, stdout 출력)

실행 완료 후 stdout에 구조화된 요약이 출력됩니다.

**Single 모드:**
```
single: sent=30 ok=28 fail=2 success=93.33% elapsed=54.123s
  rps avg=0.55 peak=1.20
  latency p50=1.8s p95=2.1s max=3.4s (28 samples)
  chain at exit: #500 (age=1.2s)
```

**Multi 모드:**
```
multi: wallets=5 sent=150 ok=148 fail=2 success=98.67% elapsed=54.5s
  rps avg=2.75 peak=4.80
  latency p50=1.6s p95=2.0s max=3.1s (148 samples)
  chain at exit: #520 (age=0.8s)
```

| 줄 | 설명 |
|----|------|
| **1줄 (메인)** | 총 sent/ok/fail, 성공률%, 총 경과 시간 |
| **rps** | 누적 평균 RPS + 관측된 최대 RPS |
| **latency** | p50/p95/max + 샘플 수. 성공 tx가 없으면 이 줄 생략 |
| **chain at exit** | 종료 시점의 블록 번호 + 마지막 fetch 경과. 헤더를 한 번도 못 받았으면 생략 |

---

## 4. 트랜잭션 로그 파일 (`-logs` 옵션)

`-logs` 플래그를 붙이면 모든 tx가 NDJSON 파일로 기록됩니다.

```bash
./evm-hive single -logs
./evm-hive multi -logs
```

파일 경로: `logs/single_20260416T103816.jsonl` 또는 `logs/multi_...`

**한 줄 예시:**
```json
{"ts":"2026-04-16T10:38:17.123+09:00","wallet":"0xdD62..F50D","txHash":"0xabc...","status":"ok","latencyMs":1234,"nonce":42}
```

| 필드 | 설명 |
|------|------|
| `ts` | 트랜잭션 완료 시각 (ISO 8601) |
| `wallet` | 지갑 short address |
| `txHash` | 트랜잭션 해시 (전체) |
| `status` | `ok` = 성공, `fail` = 실패, `timeout` = receipt 대기 시간 초과 |
| `latencyMs` | send 시작~완료까지 소요 시간 (밀리초). 실패 시 0 |
| `nonce` | 해당 tx의 nonce |
| `error` | 실패 사유 (성공 시 생략) |

---

## 5. 동작 특이사항

- **receipt timeout 시 중단**: `waitForReceipt: true`일 때 receipt timeout이 발생하면 sender loop가 자동 중단됩니다. nonce gap 연쇄를 방지하기 위함.
- **confirmed nonce 기준**: single/multi 모두 시작 시 confirmed(latest 블록 기준) nonce에서 시작합니다. mempool의 pending tx는 무시.
- **비-TTY 환경**: 파이프나 리다이렉트 시 실시간 대시보드는 비활성화되고 시작 헤더 + 종료 요약만 출력됩니다.
- **Multi 지갑 truncation**: 6개 이상 지갑 사용 시 Progress 섹션에서 상위 3 + `...` + 하위 3개만 표시됩니다.
