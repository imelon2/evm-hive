# Deep Interview Spec: EVM Parallel Stress Tool

## Metadata
- Interview ID: evm-parallel-stress-tool
- Rounds: 8
- Final Ambiguity Score: 14%
- Type: greenfield
- Generated: 2026-04-15
- Threshold: 20%
- Status: PASSED

## Clarity Breakdown
| Dimension | Score | Weight | Weighted |
|-----------|-------|--------|----------|
| Goal Clarity | 0.95 | 0.40 | 0.38 |
| Constraint Clarity | 0.88 | 0.30 | 0.26 |
| Success Criteria | 0.72 | 0.30 | 0.22 |
| **Total Clarity** | | | **0.86** |
| **Ambiguity** | | | **0.14** |

## Goal
Go 언어로 특정 EVM RPC 엔드포인트 하나를 대상으로, 고루틴 기반 지갑풀을 이용해 설정된 트랜잭션을 병렬 발사하고, 동시에 config에 나열된 read-side RPC(getBlock/getLogs 등)를 독립 주기로 병렬 호출해 부하를 주입하는 CLI 스트레스 도구. 실행 전 마스터 지갑에서 Multicall3 기반 fanout 펀딩을 수행하고, 실행 중에는 콘솔 TUI로 실시간 상태를 노출한다. **부하 지표 산출/평가는 이번 범위 밖**이며, 순수 "병렬 요청 발사 + 관찰 창구" 기능에 한정한다.

## Constraints
- 대상 체인: 임의의 EVM RPC 엔드포인트 1개(런당). chainID는 RPC에서 자동 조회.
- 지갑 서명: N개 키 지갑풀, 각자 자체 nonce 관리로 진짜 병렬 서명·전송.
- 자금 준비: 마스터 지갑에서 N개 지갑으로 사전 fanout 1회. 지갑 수가 커지면(1000~2000개 스케일) Multicall3 사용, Multicall3 배치당 호출 수는 250으로 고정(calldata 길이 제약).
- 트랜잭션 유형(모두 지원, config로 선택):
  1. 네이티브 ETH 전송(from/to/value)
  2. ERC20 transfer(contract/value)
  3. 임의 컨트랙트 호출(to/data/value/gas ABI·calldata 지정)
  4. 컨트랙트 배포(CREATE/CREATE2)
- 실행 설정: 단일 `config.yml`에서 엔드포인트, 지갑풀 크기, 마스터 키, 펀딩 value, tx 모드와 파라미터, read-side RPC 스펙, 레이트 모델을 모두 선언.
- 레이트/종료 모델 4종 모두 지원(모드 스위치):
  - duration(기간 지정, rate 무제한)
  - count(총 전송 수 고정)
  - targetRps + duration
  - hybrid(위 조합)
- Read-side RPC: config에 `[{method, intervalMs, args 템플릿}]` 리스트로 선언, 각 항목을 독립 고루틴이 자체 주기로 병렬 호출.
- 관찰: 콘솔 상 TUI(홈페이지 없음). 현재 RPS, 누적 전송/성공/실패, 읽기 RPC 호출수 등을 주기 갱신.
- 비-목표: 지표 산출/분석, 크래시 지점 자동 탐지, Prometheus export, 외부 대시보드.

## Non-Goals
- 스트레스 지표 산출(TPS 한계치, latency 분포 분석, SLO 판정 등)
- 복수 체인/복수 엔드포인트 동시 타깃(런당 1개 엔드포인트)
- 런타임 중 지갑 잔고 자동 재충전(초기 fanout 1회만)
- 웹 대시보드, HTTP 메트릭 서버, 외부 Observability 연동
- 체인 자체/노드 자체 기능 검증(오직 부하 주입)

## Acceptance Criteria
- [ ] `config.yml`을 인자로 받아 실행하는 단일 Go 바이너리가 빌드된다.
- [ ] 실행 시 RPC에서 chainID를 자동 조회해 서명에 사용한다.
- [ ] N개 지갑을 결정적(seed/HD)으로 생성하고, 마스터 지갑에서 지정 value만큼 fanout 펀딩한다.
- [ ] 지갑 수가 임계값을 넘어 단일 tx calldata 한계를 초과할 상황에서는 Multicall3를 사용하고, 배치당 250건을 초과하지 않는다.
- [ ] 네이티브 전송/ERC20 transfer/임의 컨트랙트 호출/컨트랙트 배포 4가지 tx 모드가 config 선택으로 각각 실행 가능하다.
- [ ] 지갑풀 고루틴이 각자 자체 nonce로 서명·전송해 직렬화 없이 병렬 발사된다.
- [ ] 레이트/종료 모델(duration | count | targetRps | hybrid) 4가지가 모두 config 스위치로 선택되어 동작한다.
- [ ] Read-side RPC 항목별 독립 고루틴이 `intervalMs` 주기로 `args 템플릿`을 해석해 병렬 호출한다.
- [ ] 실행 중 콘솔 TUI가 현재 RPS·누적 전송/성공/실패·읽기 RPC 호출수 등을 주기 갱신한다.
- [ ] 종료 조건 도달 시 모든 고루틴이 정상 종료되고 간단한 최종 합계가 출력된다.

## Assumptions Exposed & Resolved
| Assumption | Challenge | Resolution |
|------------|-----------|------------|
| "한계 측정이 필요하다" | 스코프 재확인 | 지표 산출은 이번 범위 밖, "병렬 요청 발사" 기능만 |
| "단일 지갑으로도 충분하다" | nonce 직렬화로 사실상 병렬 불가 | 지갑풀(N개 키) 채택 |
| "그냥 최대한 빠르게만 쏜다" | 재현성 저하 우려 | 4가지 레이트 모델(duration/count/rps/hybrid) 모두 지원 |
| "어떤 EVM 체인이든 범용 지원" | 선제조건 복잡화 | 런당 임의 RPC 엔드포인트 1개로 단순화 |
| "지갑 자금은 운영자가 수동 준비" | 1000~2000개 규모에서 비현실적 | 마스터 지갑 + Multicall3(배치 250) fanout 내장 |
| "tx 모드는 하나만 정한다" | 4가지 모두 필요 | config.yml로 모드 스위치 지원 |
| "read-side는 고정 메소드 세트" | DApp별 시나리오 다양 | config에 `{method, intervalMs, args}` 리스트 선언 |
| "관찰 출력은 로그면 된다" | 실시간 상태 필요 | 콘솔 TUI(웹 없이) |

## Technical Context
- 언어/런타임: Go. 표준 `context`/`sync`/채널 + 고루틴 풀.
- EVM 라이브러리: `go-ethereum`(abigen, types, crypto) 일반 사용 전제.
- 서명: per-wallet nonce tracker + 1559/legacy tx 자동 선택(체인 feature 탐지 전제, 세부는 plan 단계).
- Multicall3: 표준 canonical 주소(`0xcA11bde05977b3631167028862bE2a173976CA11`) 가정, 배치 사이즈 상한 250 고정.
- TUI: 콘솔 기반(예: tview/tcell 계열 후보) — 구체 선정은 plan 단계.
- 설정: 단일 `config.yml` 스키마(엔드포인트, wallet pool, funding, tx mode, rate mode, read-side rpc list).

## Ontology (Key Entities)
| Entity | Type | Fields | Relationships |
|--------|------|--------|---------------|
| Config | core | endpoint, walletPool, funding, txMode, rateMode, readRpcTasks | drives StressRun |
| MasterWallet | core | privateKey | funds WalletPool |
| WalletPool | core | size, keys[] | has many Wallet |
| Wallet | core | privateKey, address, nonce | signs Transaction |
| Transaction | core | kind(ETH/ERC20/RawCall/Deploy), to, value, data, gas | sent by Wallet |
| FundingPhase | core | useMulticall3, batchSize=250 | MasterWallet → WalletPool |
| Multicall3 | external | canonicalAddress | used by FundingPhase |
| RpcEndpoint | external | url, chainID(detected) | target of StressRun |
| ReadRpcTask | core | method, intervalMs, argsTemplate | independently scheduled |
| RateMode | core | kind(duration/count/rps/hybrid), params | bounds StressRun |
| StressRun | core | startedAt, endedAt | owns goroutines |
| ConsoleDashboard | supporting | fields(currentRps, sent, ok, fail, readCalls) | observes StressRun |

## Ontology Convergence
| Round | Entity Count | New | Changed | Stable | Stability Ratio |
|-------|-------------|-----|---------|--------|----------------|
| 1 | 5 | 5 | - | - | N/A |
| 2 | 6 | 1 | 0 | 5 | 83% |
| 3 | 7 | 1 | 0 | 6 | 86% |
| 4 | 10 | 3 | 0 | 7 | 70% |
| 5 | 11 | 1 | 0 | 10 | 91% |
| 6 | 12 | 1 | 0 | 11 | 92% |
| 7 | 15 | 3 | 0 | 12 | 80% |
| 8 | 16 | 1 | 0 | 15 | 94% |

## Interview Transcript
<details>
<summary>Full Q&A (8 rounds)</summary>

### Round 1 — Goal Clarity
**Q:** 이 스트레스 도구의 주 용도는?
**A:** 자체 EVM 노드 한계 측정 (이후 스코프 재정의: 지표 산출은 범위 밖, 병렬 요청 발사 기능만)
**Ambiguity:** 69% → 56%

### Round 2 — Constraints (wallet)
**Q:** 트랜잭션 서명 주체?
**A:** 지갑 풀(N개 키)
**Ambiguity:** 48%

### Round 3 — Goal (tx payload)
**Q:** 병렬 발사할 tx 유형?
**A:** ETH/ERC20/임의 컨트랙트 호출/배포 4가지 모두. `config.yml` 기반.
**Ambiguity:** 40%

### Round 4 — Contrarian (rate/stop)
**Q:** 병렬성·종료 모델?
**A:** 네 가지 모두 지원(duration/count/rps/hybrid)
**Ambiguity:** 35%

### Round 5 — Success Criteria (observability)
**Q:** 실행 중/종료시 관찰 출력?
**A:** 콘솔 TUI(홈페이지 없음)
**Ambiguity:** 27%

### Round 6 — Simplifier (chain target)
**Q:** 체인/엔드포인트 범위?
**A:** 임의 EVM RPC 엔드포인트 하나(런당 1개)
**Ambiguity:** 20%

### Round 7 — Constraints (funding)
**Q:** 지갑풀 자금 준비?
**A:** 마스터 지갑 → N개 지갑 fanout 펀딩. 1000~2000개 규모에서는 Multicall3 사용, 배치 상한 250.
**Ambiguity:** 17%

### Round 8 — Goal (read-side RPC shape)
**Q:** getBlock/getLogs read RPC 구성 방식?
**A:** config에 `{method, intervalMs, args 템플릿}` 리스트 선언, 각 항목 독립 고루틴.
**Ambiguity:** 14%

</details>
