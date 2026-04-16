# evm-hive `config.yml` 설정 가이드 (한국어)

`config.yml` 하나로 `single` · `multi` · `sponsor` · `gw` 서브커맨드를 모두 실행할 수 있습니다. 서브커맨드마다 요구하는 최소 필드가 다르며, 해당 서브커맨드에서 사용하지 않는 섹션은 비워도 됩니다.

- `single` 전용 로더: `LoadSingleFromFile` → `ValidateSingle`
- `multi` 전용 로더: `LoadMultiFromFile` → `ValidateMulti`
- `sponsor` 전용 로더: `LoadSponsorFromFile` → `ValidateSponsor`
- 전체 로더(하위 호환): `LoadFromFile` → `validate`

## 최상위 구조

```yaml
rpc: {...}          # 필수 (모든 서브커맨드)
transport: {...}    # 기본값 자동 채움
walletPool: {...}   # 전체 모드에서만 필수
sponsor: {...}      # sponsor 서브커맨드에서 필수
txModes:
  single: {...}     # single 서브커맨드에서 필수
  multi:  {...}     # multi 서브커맨드에서 필수
readRpcTasks: [...] # 선택 (읽기 루프용)
tui: {...}          # 선택
runtime: {...}      # 선택
```

---

## 1. `rpc` — RPC 엔드포인트

| 필드 | 타입 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `url` | string | — **필수** | `http`, `https`, `ws`, `wss` 스킴만 허용 |
| `dialTimeoutMs` | int | `10000` | 초기 다이얼 타임아웃 (ms) |

```yaml
rpc:
  url: "ws://127.0.0.1:8546"
  dialTimeoutMs: 10000
```

---

## 2. `transport` — 전송 공통 옵션

| 필드 | 타입 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `sendTimeoutMs` | int | `10000` | `eth_sendRawTransaction` 1건당 타임아웃 |
| `inflightPerWallet` | int | `1` | 지갑당 동시 in-flight 트랜잭션 개수. `single` 모드에서는 강제로 `1`로 고정 |
| `readMaxIdleConnsPerHost` | int | `32` | 읽기 전용 HTTP 풀의 호스트당 idle conn 수 |
| `senderMaxIdleConnsPerHost` | int | `256` | 쓰기용 HTTP 풀의 호스트당 idle conn 수 |
| `receiptTimeoutMs` | int | `30000` | `waitForReceipt: true`일 때 receipt 폴링 타임아웃 |
| `receiptPollMs` | int | `500` | receipt 폴링 주기. `receiptTimeoutMs` 이하여야 함 |
| `progressRefreshMs` | int | `100` | 진행바 리프레시 주기 |

```yaml
transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
  receiptTimeoutMs: 30000
  receiptPollMs: 500
  progressRefreshMs: 100
```

---

## 3. `walletPool` — 파생 지갑 풀 (전체 모드)

| 필드 | 타입 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `seed` | string | — | mnemonic 또는 raw seed. `EVM_HIVE_SEED` 환경변수가 존재하면 덮어씀 |
| `size` | int | — | `[1, 2000]` 범위의 지갑 수 |

```yaml
walletPool:
  seed: "test test test test test test test test test test test junk"
  size: 50
```

---

## 4. `sponsor` — 마스터 키 / 자금 분배

`sponsor` 서브커맨드 실행과 `gw`의 사전 분배 단계에서 사용됩니다.

| 필드 | 타입 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `masterKeyEnvVar` | string | `EVM_HIVE_MASTER_KEY` | 조회할 환경변수 이름 |
| `masterKey` | string | — | YAML 인라인 키 (환경변수가 비어있을 때 사용). 0x 접두 가능, 64 hex chars |
| `nativeValue` | string | — **필수** | 지갑당 분배할 native wei. decimal 정수 문자열 |
| `erc20` | object | 선택 | `{ contract, amount }` 로 ERC20 분배 |
| `multicallAddress` | string | `0xcA11bde05977b3631167028862bE2a173976CA11` | Multicall3 주소 |
| `maxGasPerBatch` | uint64 | `8000000` | 배치 1건당 gas 상한. `> 21000`이어야 함 |

마스터 키 우선순위: 환경변수 → YAML `masterKey`.

```yaml
sponsor:
  masterKey: "0x2a80cfc5...ad7"    # 테스트용. 운영에서는 env 사용
  nativeValue: "10000000000000000" # 0.01 ETH
  multicallAddress: "0xcA11bde05977b3631167028862bE2a173976CA11"
  maxGasPerBatch: 8000000
  erc20:
    contract: "0x..."
    amount:   "1000000"
```

---

## 5. `txModes.single` — 단일 지갑 루프

| 필드 | 타입 | 설명 |
| --- | --- | --- |
| `kind` | string | `eth_transfer` / `erc20_transfer` / `raw_call` / `deploy` |
| `masterKey` | string | **필수**. 64 hex chars (0x 접두 허용). **env 덮어쓰기 없음** |
| `waitForReceipt` | bool | `true` 면 receipt 수신 후 다음 tx 전송 |
| `params` | map | `kind`별 필수 파라미터 (아래 표) |
| `rateMode` | object | 전송 속도 모드 (6장 참조) |

### `params` — kind별 필수 키

| kind | 필수 키 |
| --- | --- |
| `eth_transfer` | `to`, 그리고 `nativeValue` 또는 `value` 중 하나. 선택: `txType` (`legacy` \| `eip1559`) |
| `erc20_transfer` | `contract`, `to`, `amount` |
| `raw_call` | `to`, `data` |
| `deploy` | `bytecode` |

```yaml
txModes:
  single:
    kind: eth_transfer
    masterKey: "0x2a80cfc5...ad7"
    waitForReceipt: true
    params:
      txType: "legacy"
      to: "0x951001393885fEbdE285C84C0d33616D5cEC8b3b"
      nativeValue: "10000000000000000"
    rateMode:
      kind: count
      count: 30
```

---

## 6. `rateMode` — 전송 속도 모드

`single.rateMode`와 `multi.rateMode`에서 공통으로 사용됩니다. 지원 `kind`는 5가지입니다.

| kind | 필수 필드 | 의미 |
| --- | --- | --- |
| `count` | `count` | 정확히 N건 전송 후 종료 |
| `duration` | `durationMs` | D 밀리초 동안 전속력으로 전송 |
| `targetRps` | `targetRps` | 초당 R개 페이스 (무한, Ctrl+C 종료) |
| `hybrid` | `targetRps` + `durationMs` | 초당 R개 페이스 + D ms 후 종료 |
| `interval` | `intervalMs` | **N ms 간격으로 1건씩 전송 (무한)**. `waitForReceipt=true`면 receipt 수신 후 N ms 대기, `waitForReceipt=false`면 send 직후 N ms 대기 |

### 예시

```yaml
# 총 100건만 전송
rateMode:
  kind: count
  count: 100

# 30초 동안 전속력 전송
rateMode:
  kind: duration
  durationMs: 30000

# 초당 200건 페이스 유지 (수동 중단)
rateMode:
  kind: targetRps
  targetRps: 200

# 초당 200건 페이스로 60초 전송 후 종료
rateMode:
  kind: hybrid
  targetRps: 200
  durationMs: 60000

# 1초 간격으로 1건씩 (waitForReceipt가 시점을 결정)
rateMode:
  kind: interval
  intervalMs: 1000
```

> `interval` 모드에는 정지 조건이 없으므로 `Ctrl+C` 또는 외부 종료 신호로만 멈춥니다.

---

## 7. `txModes.multi` — 다중 지갑 병렬 루프

`account/privatekey` 파일의 상위 `keyCount`개 키를 로드해 각 지갑별로 독립적인 sender 루프를 실행합니다.

| 필드 | 타입 | 설명 |
| --- | --- | --- |
| `kind` | string | `single`과 동일한 네 가지 tx 종류 |
| `keyCount` | int | `[1, 2000]` 범위의 지갑 수 |
| `waitForReceipt` | bool | 지갑별로 receipt 대기 여부 |
| `params` | map | `single.params`와 동일한 스키마 |
| `rateMode` | object | 지갑 **1개당** 속도 (`targetRps=R` → 시스템 총합은 `keyCount × R`) |

```yaml
txModes:
  multi:
    kind: eth_transfer
    keyCount: 5
    waitForReceipt: true
    params:
      txType: "legacy"
      to: "0x951001393885fEbdE285C84C0d33616D5cEC8b3b"
      nativeValue: "0"
    rateMode:
      kind: interval
      intervalMs: 2000   # 지갑당 2초 간격
```

> 다중 지갑 모드는 사전에 `sponsor` 또는 외부 수단으로 각 지갑에 잔고가 이미 충전되어 있다고 가정합니다.

---

## 8. `readRpcTasks` — 읽기 RPC 태스크 (선택)

주기적으로 읽기 RPC를 호출해 노드 상태를 함께 기록합니다.

| 필드 | 타입 | 설명 |
| --- | --- | --- |
| `method` | string | **필수**. 예: `eth_blockNumber`, `eth_getBalance` |
| `intervalMs` | int | `> 0`. 호출 주기 |
| `args` | map | 메서드별 인자. 템플릿 문자열 허용 |

```yaml
readRpcTasks:
  - method: eth_blockNumber
    intervalMs: 1000
  - method: eth_getBalance
    intervalMs: 2000
    args:
      address: "{{wallet.0}}"
      block:   "latest"
```

---

## 9. `tui`, `runtime` (선택)

| 섹션 | 필드 | 기본값 | 설명 |
| --- | --- | --- | --- |
| `tui` | `refreshMs` | `500` | TUI 상위 레이아웃 갱신 주기 |
| `runtime` | `gracefulDrainSeconds` | `5` | Ctrl+C 후 in-flight tx를 기다리는 최대 시간 |

```yaml
tui:
  refreshMs: 500
runtime:
  gracefulDrainSeconds: 5
```

---

## 9-b. 실행 중 TUI 표시 항목

`single` · `multi` 실행 시 콘솔에는 다음 정보가 함께 표시됩니다 (설정이 아니라 런타임 렌더링입니다). TUI 렌더링 엔진은 **bubbletea** 기반이며, 헤더는 정적 1회 출력이고 대시보드는 주기적(`progressRefreshMs`)으로 갱신됩니다. 비-TTY 환경에서는 대시보드가 조용히 비활성화됩니다.

**시작 헤더**
- `endpoint` + `chainID (<name>)`: `mainnet`, `sepolia`, `anvil`, `local`, `holesky` 등 자동 매핑
- `txType`: 프로브 결과 / params.txType 오버라이드 여부
- `receipt`: `on (30000ms timeout, 500ms poll)` 또는 `off`
- `mode`: rateMode 요약 (`count=30`, `interval=1s`, `targetRps=100 for 30s` 등)

**진행 바 아래 stats 줄** (매 tick 갱신)
- `rps now=X avg=X peak=X`: sliding window / 누적 평균 / 관측된 최대
- `success: NN.NN%`: ok / (ok+fail)
- `ok:N fail:N` (multi는 추가로 `sent:N`)

**Chain 줄** (체인 헤더 수신 후)
- `chain: #<blockNumber> age=<s> | baseFee <g.gg> gwei | tip <g.gg> gwei | gasPrice <g.gg> gwei`
- baseFee가 없는 체인(legacy)은 `n/a`로 표시

**Latency 줄** (receipt 또는 send 완료 시점 기준 수집, 1건 이상 수집되면 표시)
- `latency: p50=Xms p95=Yms max=Zms (N samples)`

**Events 줄** (최근 최대 5건, 오래된 → 최신 순)
- `WARN`/`ERR` 색상 표시: send timeout, send failed, receipt timeout, receipt status=0, nonce rollback

**종료 summary**
- `sent=N ok=N fail=N success=NN.NN% elapsed=...`
- `rps avg=... peak=...`
- `latency p50=... p95=... max=... (N samples)` (수집된 경우만)
- `chain at exit: #block (age=...)`

이 표시들은 설정 없이 기본 동작합니다. 비-TTY 환경(파이프/리다이렉트)에서는 progress는 조용히 비활성화되고 헤더·summary만 출력됩니다.

**`-logs` 플래그**: `./evm-hive single -logs` 또는 `./evm-hive multi -logs`로 실행하면 `logs/single_<YYYYMMDDTHHmmss>.jsonl` (또는 `multi_...`) 파일에 전송된 모든 트랜잭션이 NDJSON 형태로 기록됩니다. 각 줄에는 `ts`, `wallet`, `txHash`, `status`(ok/fail/timeout), `latencyMs`, `nonce`, `error`(실패 시) 정보가 포함됩니다.

---

## 10. 환경변수 오버라이드

| 환경변수 | 덮어쓰는 필드 |
| --- | --- |
| `EVM_HIVE_SEED` | `walletPool.seed` |
| `EVM_HIVE_MASTER_KEY` (또는 `sponsor.masterKeyEnvVar`로 지정한 이름) | `sponsor.masterKey` (단, `txModes.single.masterKey`는 덮어쓰지 **않음**) |

---

## 11. 전체 예시 (single + multi 동시 탑재)

```yaml
rpc:
  url: "ws://127.0.0.1:8546"
  dialTimeoutMs: 10000

transport:
  sendTimeoutMs: 10000
  senderMaxIdleConnsPerHost: 256
  receiptTimeoutMs: 30000
  receiptPollMs: 500
  progressRefreshMs: 100

sponsor:
  masterKey: "0x2a80cfc562233ec8b78f923f592f6fbaae78c3f3484896227bca901f09af5ad7"
  nativeValue: "10000000000000000"
  multicallAddress: "0xcA11bde05977b3631167028862bE2a173976CA11"
  maxGasPerBatch: 8000000

txModes:
  single:
    kind: eth_transfer
    masterKey: "0x2a80cfc562233ec8b78f923f592f6fbaae78c3f3484896227bca901f09af5ad7"
    waitForReceipt: true
    params:
      txType: "legacy"
      to: "0x951001393885fEbdE285C84C0d33616D5cEC8b3b"
      nativeValue: "0"
    rateMode:
      kind: interval
      intervalMs: 1000

  multi:
    kind: eth_transfer
    keyCount: 5
    waitForReceipt: true
    params:
      txType: "legacy"
      to: "0x951001393885fEbdE285C84C0d33616D5cEC8b3b"
      nativeValue: "0"
    rateMode:
      kind: count
      count: 30
```

## 12. 자주 발생하는 검증 오류

| 오류 메시지 | 원인 |
| --- | --- |
| `field rpc.url: scheme "..." is not allowed` | http/https/ws/wss 이외의 스킴 사용 |
| `field walletPool.size: must be in [1, 2000]` | 지갑 수 범위 초과 |
| `field funding.maxGasPerBatch: must be > 21000` | 너무 작은 gas 상한 |
| `field transport.receiptPollMs (...) must be <= transport.receiptTimeoutMs` | 폴링 주기가 타임아웃보다 큼 |
| `field ... .kind: invalid value, must be one of duration, count, targetRps, hybrid, interval` | 지원되지 않는 rateMode |
| `field ... .intervalMs: must be > 0 for kind "interval"` | `interval` 모드에서 `intervalMs` 누락 |
| `field txModes.single.masterKey: must be 64 hex chars` | 프라이빗 키 길이/포맷 오류 |

---

필요하면 각 서브커맨드별 최소 YAML 스니펫이나 ERC20 전용 예시도 추가할 수 있습니다.
