# Libtorrent Parity for High-Concurrency Swarm Efficiency Implementation Plan

## 2026-12-02 下一阶段：最终堆 partial 消融

沿用已批准的 `docs/performance/parity-design-20261201.md` 和报告的后续顺序，由当前会话执行。先比较独立开关，不将 libtorrent 的动态 partial 压力策略误称为恒定 partial 优先；本轮不实现 whole-piece 或软预算、不改变 Agent。

- [x] 对照本地 libtorrent `src/piece_picker.cpp:1974` 与 `src/request_blocks.cpp:97`，记录 partial 优先与整片偏好的取舍。
- [x] `request-partial_test.go` 复现候选已保留 partial、最终 heap 却选择新 piece；覆盖关闭、urgency、readahead、ownership、稀有度和 peer 无 partial 时回退。
- [x] `config.go` 添加默认关闭的 `PreferPartialPieces`；`requesting.go` 仅在同优先级、ownership 判断后、非 readahead/非 webseed 分支加入 partial 优先。原候选树不改，不新增扫描或硬限制。
- [x] `benchmark/swarm-peer`、`swarm-reference/run.py` 与 `series.py` 增加独立开关与 manifest 记录；同一二进制两臂均 pipeline on，只切 partial 优先。
- [x] 本机相关包、Python 契约及 Linux focused race 通过后，devbox 运行 128 MiB×50 五组交替 A/B。双方 250/250 正确，配对 p50 -4.32%、t90 -5.75%、t100 -7.30%，但仅三组更快，p25 +6.13%。
- [x] 中文记录结果和下一步；非稳定负向故保留默认关闭的消融开关，不判为稳定收益、不进入 512 MiB。清理本轮快照、二进制与 payload，不 push；原始结果与离线 startup 指标保留。
- [ ] 下一小步参考 `peer_connection.cpp::picker_options` 的启动期（本地源码默认完整 piece 少于 4）与后续 rarest-first 切换，先设计独立消融；不与全程 partial、whole-piece、软预算同时改。关注首片/首次上传和 p25，不只 t100。

## 2026-12-01 执行修订（优先于下面的旧步骤）

设计见 `docs/performance/parity-design-20261201.md`。用户已授权按需执行；本轮在当前会话实施，不派生代理。

- [x] 在 torrent `benchmark/swarm-peer/main.go` 增加独立 Go peer，复用公开配置/API；原有机制单测保留。
- [x] 在 torrent `benchmark/swarm-reference` 实现共享编排器（保留 Agent 旧脚本的现有未提交删除）；复用相同 fixture、拓扑、屏障和结束窗口，补齐缺失/重复/失败与场景匹配测试。
- [x] 修复进程内 Go 超时结果落盘及周期采样；修复 Swarm Lab 结果被 reset 删除和失败不归档。
- [x] Linux smoke 验证成功/超时均落盘，完成后上传继续计数，每轮清理临时数据。
- [x] 修复有界候选扫描丢失每 torrent 分片偏好，复现旧代码失败并覆盖 readahead/urgency/partial/rarity；单轮未见明确加速，不冒充已通过性能门禁。
- [x] 修复空队列使 watchdog 永久失效，增加 timer Pause 与真实 TCP 扣住一块的恢复回归；仅修故障正确性，不要求健康 swarm 加速。
- [x] 实验 opt-in pipeline 半窗低水位补请求，覆盖真实 TCP 部分无响应；五组 t100 全部变慢、配对中位数 +14.85%，已撤回，不改 Agent 默认值。
- [x] 完成 128 MiB × 50 的 Go / libtorrent 五组交替基线，双方 250/250 正确；未达到 parity。
- [x] 完成单变量低水位补请求五组对照，双方 250/250 正确；负向候选不进入放大测试。
- [x] 单列真实 netem payload 诊断（50 ms RTT / 0% loss、一组、双方 50/50）；未冒充五轮或 1% loss 门禁，role-aware 不扩大无依据矩阵。
- [ ] whole-piece/partial 使用 torrent 级字节与连接软预算，而非旧 Task 5 的硬 cap；先过传播指标筛选，再做 512 MiB×50 三组与 1 GiB×50 至少三组确认。
- [x] 汇总中文结论和全部尝试，整理 devbox，分别本地提交两仓变更；不 push，不改 Agent 生产默认/依赖。

参考版本改为已安装的 **libtorrent 2.0.8.0**，不声称已验证 RC_2_1。大种为主要验收；原 128 MiB 仅筛选。未全完成的 t100 无效，失败保留并进入分母；上传总量统一到 swarm 结束信号附近，并记录各 peer 实际采样时刻。网络整形与主机资源影响分开记录。

旧 Task 1–4 的实现提交已存在，但其完整实验门禁并未全部通过，不能整项勾选。状态：Task 1 本轮重建统一对照；Task 2/3 已实现，故障/异构链路门禁仍待补；Task 4 已实现并补 role/optimistic 回归，收益仍待重复验证；Task 5/6 未完成。当前执行状态以上方清单与中文结果报告为准，旧步骤保留用于追溯。

本轮恢复测试基建与请求正确性，性能候选继续 opt-in；任何远端 push 或 BreezeAgent 生产默认/依赖调整都必须先向用户说明并等待确认。下面旧验收项中的速度阈值仅是必要证据，不替代此确认，也不用于否定已经复现的故障修复。1 GiB 不是日常门禁；未做的 RTT/loss、异构/churn 和产品路径验证不得勾选。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Improve t90/t100 and aggregate transfer efficiency for one-seed, many-leecher swarms, with a repeatable libtorrent reference comparison and a target of staying within 5% of libtorrent completion time.

**Architecture:** First add a network-level reference harness using libtorrent `RC_2_1` and the existing Go swarm benchmark contract. Then improve the request lifecycle in the highest-value order: per-request deadlines and snubbing, short-window peer rate and queue-time estimates, rate-aware adaptive request windows, role-aware upload scheduling, and finally whole-piece affinity with bounded partial pieces. Endgame and Super Seeding remain opt-in until the earlier work is measured.

**Tech Stack:** Go 1.27, current `github.com/anacrolix/torrent`, libtorrent `RC_2_1` at `e048c7d3`, Python libtorrent binding, Linux devbox, TCP loopback plus netem, JSONL benchmark results.

**Spec:** User requirements dated 2026-12-01 plus `docs/performance/swarm-optimization-plan.md`.

## Global Constraints

- The authoritative implementation repository is `D:\project\torrent`; do not duplicate optimization work in `D:\project\Breeze\torrent`.
- Do not spawn subagents unless the user explicitly changes that instruction.
- Keep all optimization features independently enableable and preserve feature-off behavior.
- Benchmark payloads, downloaded data, temporary torrents, and dependency builds stay under `$HOME` on devbox, never in the Git worktree.
- Commit reusable scripts, tests, and summarized results; do not commit temporary payloads or raw container build contexts.
- Use libtorrent `RC_2_1` commit `e048c7d3c9ec0f02f63bd2f10fe60734c4f6ec5f` for reference runs.
- Default comparison: 1 seed, 50 leechers, 128 MiB payload, 100 Mbps seed upload, 20 Mbps leecher upload, 50 ms RTT, 0% and 1% loss, five runs.
- Confirm wins with 100 leechers or 1 GiB before changing BreezeAgent production defaults.
- The primary target is `t100 <= 1.05 * libtorrent t100`; secondary targets are `t90 <= 1.05 * libtorrent t90`, `swarm_upload_ratio <= 1.02`, and five-of-five successful runs.
- Do not tune `30/16` connection and upload-slot constants further without evidence that connection or slot count is the limiting factor.
- Do not use Super Seeding as a completion-time optimization; its measured effect is lower waste and slower completion.

## Benefit-Ordered Scope

| Priority | Work | Expected benefit | Why now |
| --- | --- | --- | --- |
| P0 | libtorrent reference harness | Unknown today | Existing tests cannot prove parity or identify the largest gap |
| P1 | Per-request timeout and snub | High t90/t100 benefit | Current watchdog can leave one stale block alive while other chunks make progress |
| P2 | Short-window rate and queue-time estimates | High request-pipeline benefit | Current rate is a lifetime average, and BreezeAgent does not enable the pipeline |
| P3 | Reciprocity-aware leecher upload scheduling | Medium-high aggregate benefit | Current all-swarm choker treats leechers like seeds and ignores download reciprocation |
| P4 | Whole-piece affinity and partial-piece cap | Medium tail and CPU benefit | Prevent fragmentation and reduce hash/disk churn on fast peers |
| P5 | Re-test Endgame and Super Seeding | Conditional | Both are completed features, but current evidence does not support enabling them for speed |

## Review Focus

- A stale request must not cause healthy requests on the same connection to be cancelled.
- A promoted endgame holder or duplicated request must never produce a panic or duplicate wire request.
- New peers, idle peers, choked peers, and peers with zero samples must get a bounded request window without division-by-zero or oscillation.
- A leecher scheduler must retain an optimistic path for new peers rather than collapsing into permanent fastest-peer starvation.
- Every new scheduler or estimator must preserve disabled/default behavior and pass feature-off regression tests.

---

### Task 1: Add the Libtorrent Reference Benchmark and Current-Go Baseline

**Files:**
- Create: `benchmark/libtorrent/peer.py`
- Create: `benchmark/libtorrent/run_swarm.py`
- Create: `benchmark/libtorrent/compare_results.py`
- Create: `benchmark/libtorrent/test_compare_results.py`
- Create: `benchmark/libtorrent/README.md`
- Modify: `docs/performance/swarm-test-plan.md`
- Output: `docs/performance/libtorrent-parity-20261201.md`
- Output: `docs/performance/libtorrent-parity-20261201.jsonl`

**Interfaces:**
- Consumes: an existing `.torrent` file, payload directory, tracker URL, peer count, per-process upload/download limits, run duration, and output path.
- Produces: one JSON object per peer with `client`, `role`, `peer_index`, `completed_at_ns`, `downloaded_bytes`, `uploaded_bytes`, `download_limit`, `upload_limit`, and `error`.
- `run_swarm.py` must expose `--client libtorrent`, `--leechers N`, `--torrent PATH`, `--data-root PATH`, `--tracker URL`, `--seed-upload-bps N`, `--leecher-upload-bps N`, `--timeout-seconds N`, and `--output PATH`.
- `compare_results.py` must consume two JSONL files containing the same scenario identity and print p50/p90/p100, seed utilization, swarm upload ratio, failures, and relative ratios.
- The current-Go arm runs `go test -run '^$' -bench '^BenchmarkSwarmTransfer$' -benchtime=1x` with the existing `TORRENT_SWARM_*` variables and writes through `TORRENT_SWARM_RESULT_FILE`.

- [ ] **Step 1: Write the failing comparison test**

Create `benchmark/libtorrent/test_compare_results.py` with one case containing three successful Go peers and three successful libtorrent peers. Assert p50, p90, p100, failure count, and relative `t100` ratio using exact expected values.

- [ ] **Step 2: Run the test and verify it fails**

Run: `python3 -m unittest benchmark/libtorrent/test_compare_results.py -v`

Expected: FAIL because `compare_results.py` or its percentile function does not exist.

- [ ] **Step 3: Implement the comparison utility**

Implement nearest-rank percentiles and schema validation in `compare_results.py`. Reject mixed scenario identities rather than producing a misleading comparison.

- [ ] **Step 4: Verify the comparison utility passes**

Run: `python3 -m unittest benchmark/libtorrent/test_compare_results.py -v`

Expected: PASS.

- [ ] **Step 5: Prove libtorrent binding availability or build it on devbox**

Run on devbox: `python3 -c "import libtorrent as lt; print(lt.version)"`.

If import fails, build the binding from pinned libtorrent `e048c7d3` under `$HOME/libtorrent-reference` using `bindings/python/setup.py`. Record the exact build command and resulting version in `benchmark/libtorrent/README.md`.

If the binding cannot be built on devbox because of missing Boost/Python prerequisites, fall back to a minimal C++ peer built from the same pinned source and emit the same JSON schema. Do not use a full GUI client as the reference because unrelated application overhead would invalidate the comparison.

- [ ] **Step 6: Implement the libtorrent peer process**

Implement one process per libtorrent peer. Disable DHT, PEX, LSD, uTP, IPv6, and port forwarding so the tracker supplies the same controlled topology used by the Go benchmark. Apply upload/download limits with torrent rate-limit APIs. Emit the completion record atomically after the torrent reaches `seeding`.

- [ ] **Step 7: Implement the swarm orchestrator**

Start the seed, wait until it reports complete, start all leechers, record one shared start timestamp before dispatching, then wait for all peer records or timeout. Start peers with a bounded concurrency ramp identical to the Go benchmark.

- [ ] **Step 8: Smoke-test with three leechers**

Run: `python3 benchmark/libtorrent/run_swarm.py --client libtorrent --leechers 3 ...`

Expected: three valid completion records, unique peer indexes, and matching SHA-256 payloads.

- [ ] **Step 9: Run the current-Go and libtorrent baseline**

Run the same 128 MiB, 1 seed, 50 leecher scenario for both arms five times with 50 ms RTT and 1% loss. Preserve raw JSONL and summarize medians in `docs/performance/libtorrent-parity-20261201.md`.

- [ ] **Step 10: Commit**

```bash
git add benchmark/libtorrent docs/performance/swarm-test-plan.md docs/performance/libtorrent-parity-20261201.md docs/performance/libtorrent-parity-20261201.jsonl
git commit -m "test(perf): add libtorrent swarm reference benchmark"
```

**Decision gate:** Do not start Task 2 until the reference run is reproducible and the current-Go/libtorrent delta is documented.

---

### Task 2: Replace Connection-Wide Stall Recovery with Per-Request Deadlines and Snubbing

**Files:**
- Create: `request-deadline.go`
- Create: `request-deadline_test.go`
- Modify: `request-stall.go`
- Modify: `peerconn.go`
- Modify: `request-stall_test.go`
- Modify: `endgame_test.go` only if holder timestamp helpers require coverage

**Interfaces:**
- Consumes: `requestState.holders map[*PeerConn]time.Time` and existing `ClientConfig.RequestStallTimeout`.
- Produces: `func (t *Torrent) expiredRequestIndexes(peer *PeerConn, now time.Time, timeout time.Duration) []RequestIndex`.
- Produces: `func (cn *PeerConn) cancelExpiredRequestsLocked(now time.Time, timeout time.Duration) int`.
- Produces: `func (cn *PeerConn) setRequestSnubbedLocked(bool)`.
- `nominalMaxRequests()` returns `1` while `requestSnubbed` is true.

- [ ] **Step 1: Write failing per-request expiry tests**

Cover one old request and one recent request held by the same peer. Assert only the old request is returned and cancelled. Add a test proving useful data clears the snubbed state.

- [ ] **Step 2: Run the focused tests and verify failure**

Run: `go test . -run 'TestRequestDeadline|TestRequestSnub' -count=1`

Expected: FAIL because the deadline helpers and snub state do not exist.

- [ ] **Step 3: Implement holder-age lookup**

Make `requestState` expose the issue time for a specific holder, falling back to `requestState.when` for legacy single-holder state. Do not infer a last progress time from unrelated requests.

- [ ] **Step 4: Implement targeted cancellation and snubbing**

On timer expiry, cancel only expired request indexes, set `requestSnubbed`, and wake peers with empty request queues. On useful chunk receipt, clear `requestSnubbed` and restore the normal nominal request window.

- [ ] **Step 5: Re-arm the timer from the earliest request deadline**

Replace the current peer-wide `requestProgressAt` reset semantics. Recompute the next deadline from active requests after every request add, completion, cancel, reject, timeout, and re-arm.

- [ ] **Step 6: Run focused and root tests**

Run: `go test . -run 'Test(Request|Endgame|Swarm)' -count=1 -timeout=120s`

Run: `go test -p=1 -vet=off -count=1 -timeout=180s .`

Expected: PASS.

- [ ] **Step 7: Benchmark against Task 1 baseline**

Run the same five-run 50-leecher scenario for current baseline and per-request snub. Report completion percentiles, timeout count, duplicate bytes, seed utilization, and request recovery count.

- [ ] **Step 8: Commit**

```bash
git add request-deadline.go request-deadline_test.go request-stall.go request-stall_test.go peerconn.go
git commit -m "fix(request): expire and snub individual stalled requests"
```

**Acceptance gate:** Keep the change only if success remains 5/5 and median t90 or t100 improves without increasing waste by more than 1%.

---

### Task 3: Add Short-Window Peer Rate and Queue-Time Estimation, Then Enable the Adaptive Pipeline in BreezeAgent

**Files:**
- Create: `request-rate-estimator.go`
- Create: `request-rate-estimator_test.go`
- Modify: `chunk-source.go`
- Modify: `request-window.go`
- Modify: `requesting.go`
- Modify: `peerconn.go`
- Modify: `config.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\config\config.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\torrent\manager.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\torrent\manager_swarm_config_test.go`

**Interfaces:**
- Produces: `type requestRateEstimator` with `add(bytes int64, now time.Time)`, `recentRate(now time.Time) float64`, and `queueTime(outstandingBytes int64, now time.Time) time.Duration`.
- Produces: `func (p *PeerConn) requestQueueTime(extraBytes int64) time.Duration`.
- Extends `TorrentSwarmConfig` with `RequestPipelineEnabled`, `RequestPipelineMinRequests`, `RequestPipelineMaxRequests`, and `RequestPipelineQueueMillis`.
- Preserves legacy behavior when `request_pipeline_enabled` is absent or false.

- [ ] **Step 1: Write failing estimator tests**

Assert that a peer with no samples uses the configured fallback, a new peer uses the swarm average, a peer idle for more than 30 seconds uses its peak, and a recent peer uses its short-window rate.

- [ ] **Step 2: Write failing BreezeAgent compatibility tests**

Assert that an old config without request-pipeline fields keeps the legacy peak-window behavior and that an explicit `request_pipeline_enabled=true` reaches `torrent.ClientConfig.RequestPipeline` with exact values.

- [ ] **Step 3: Run focused tests and verify failure**

Run in `D:\project\torrent`: `go test . -run 'TestRequestRateEstimator|TestRequestQueueTime' -count=1`.

Run in `D:\project\Breeze\BreezeAgent`: `go test ./internal/config ./internal/torrent -run 'Test.*RequestPipeline' -count=1`.

Expected: FAIL because the estimator and Agent fields do not exist.

- [ ] **Step 4: Implement the estimator and queue-time API**

Use eight one-second buckets, peak-rate fallback after 30 seconds without useful payload, and swarm-average startup for new peers. Clamp invalid rates and expose zero/unknown state explicitly.

- [ ] **Step 5: Use queue time in request allocation and stealing**

Replace raw outstanding-count comparisons in `lessByValue` and the steal path with queue-time comparisons where rates are known. Preserve count-based tie-breaks so deterministic ordering remains testable.

- [ ] **Step 6: Wire RequestPipeline through BreezeAgent configuration**

Add JSON fields, defaults, normalization, and tests. Set the candidate profile to `min=2`, `max=64`, `queue_time=2s`, but keep it feature-gated until benchmarking passes.

- [ ] **Step 7: Run focused and root tests**

Run: `go test . -run 'Test(Request|Adaptive|Swarm)' -count=1 -timeout=120s`.

Run: `go test -p=1 -vet=off -count=1 -timeout=180s .`.

Run in BreezeAgent: `go test ./internal/config ./internal/torrent -count=1 -timeout=120s`.

- [ ] **Step 8: Run the three-arm benchmark**

Compare current-Go baseline, per-request snub, and snub plus rate-aware pipeline against libtorrent using the Task 1 scenario.

- [ ] **Step 9: Commit**

```bash
git add request-rate-estimator.go request-rate-estimator_test.go chunk-source.go request-window.go requesting.go peerconn.go config.go
git commit -m "perf(request): estimate per-peer queue time"
```

Commit BreezeAgent configuration separately after the library benchmark passes.

**Acceptance gate:** The pipeline remains disabled in BreezeAgent unless it improves t90 or t100 by at least 3% over per-request snub alone and does not increase failures.

---

### Task 4: Add Reciprocity-Aware Leecher Upload Scheduling

**Files:**
- Modify: `seed-choker.go`
- Modify: `seed-choker_test.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\torrent\manager.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\torrent\manager_swarm_config_test.go`
- Modify: `D:\project\Breeze\BreezeAgent\internal\config\config.go`

**Interfaces:**
- Extends `seedChokerPeer` with `DownloadedInLastRound int64`.
- Add `SeedChokerReciprocal` as a mode used only while the local torrent is not seeding.
- Seed behavior remains `round-robin`, `anti-leech`, or `fastest-upload`.
- Leecher behavior evaluates priority, reciprocal download rate, useful rare-piece availability, upload quota, waiting time, then peer ID.
- Optimistic slots remain excluded from normal slots and rotate with the existing deterministic rules.

- [ ] **Step 1: Write failing role-specific choker tests**

Assert that a seeding torrent still uses the requested seed mode, a leecher prefers the peer reciprocating useful data, a new peer remains eligible for one optimistic slot, and feature-off preserves all-peer upload behavior.

- [ ] **Step 2: Run the focused tests and verify failure**

Run: `go test . -run 'TestSeedChokerLeecherReciprocal|TestSeedChokerRoleSpecific' -count=1`.

Expected: FAIL because reciprocal mode and downloaded-round accounting do not exist.

- [ ] **Step 3: Track reciprocal download progress**

Snapshot payload bytes received from each peer at each choker round. Do not use lifetime totals for ordering.

- [ ] **Step 4: Implement reciprocal ordering with deterministic tie-breaks**

Prefer reciprocal peers without excluding new peers from the optimistic slot. Keep minimum service time and quota hysteresis to avoid per-second churn.

- [ ] **Step 5: Run focused and root tests**

Run: `go test . -run 'Test(SeedChoker|UploadChoker|Swarm)' -count=1 -timeout=120s`.

Run: `go test -p=1 -vet=off -count=1 -timeout=180s .`.

- [ ] **Step 6: Benchmark and decide defaults**

Compare round-robin and reciprocal modes for leechers under the full target. Keep reciprocal opt-in unless it improves t100 or peer fairness without increasing seed utilization dependence.

- [ ] **Step 7: Commit**

```bash
git add seed-choker.go seed-choker_test.go
git commit -m "perf(upload): add reciprocal leecher scheduling"
```

**Acceptance gate:** Reciprocal mode must not reduce success rate or cause zero-byte peers. If it does, retain only the observability and leave the scheduler disabled.

---

### Task 5: Add Fast-Peer Whole-Piece Affinity and a Partial-Piece Cap

**Files:**
- Modify: `requesting.go`
- Modify: `internal/request-strategy/order.go`
- Modify: `internal/request-strategy/order_test.go`
- Modify: `requesting_test.go`
- Modify: `config.go`

**Interfaces:**
- Add `RequestPipelineConfig.WholePieceThreshold time.Duration` and `RequestPipelineConfig.MaxPartialPiecesPerPeer int`.
- A peer whose estimated rate can finish a whole piece within `WholePieceThreshold` receives unclaimed blocks from the same piece before selecting another partial piece.
- Once partial-piece count exceeds the cap, partial completion takes priority and whole-piece affinity is disabled.

- [ ] **Step 1: Write failing ordering tests**

Assert that a fast peer receives contiguous blocks when the whole-piece threshold is met, that a slow peer still fills partial pieces first, and that partial count never exceeds the configured cap.

- [ ] **Step 2: Run the focused tests and verify failure**

Run: `go test ./internal/request-strategy . -run 'Test(WholePiece|PartialPieceLimit)' -count=1`.

Expected: FAIL because the new ordering policy does not exist.

- [ ] **Step 3: Implement whole-piece affinity as a deterministic ordering rule**

Do not randomize the result. Use current piece order as the tie-break and reserve contiguous blocks only when sufficient request-window capacity exists.

- [ ] **Step 4: Implement the partial-piece cap**

Count distinct pieces with outstanding requests per peer. When the cap is reached, force `prioritize_partials` behavior until the count falls.

- [ ] **Step 5: Run focused and root tests**

Run: `go test . -count=1 -timeout=180s`.

- [ ] **Step 6: Benchmark and keep only measured wins**

Compare against the best prior arm. Reject the change if t100 does not improve and partial-piece count or CPU does not fall.

- [ ] **Step 7: Commit**

```bash
git add requesting.go internal/request-strategy/order.go internal/request-strategy/order_test.go requesting_test.go config.go
git commit -m "perf(request): prefer whole pieces for fast peers"
```

---

### Task 6: Re-evaluate Endgame and Super Seeding After the Request and Upload Paths Are Stable

**Files:**
- Modify: `endgame.go` and `endgame_test.go` only if the control results justify adaptive endgame.
- Modify: `super-seeding.go` and `super-seeding_test.go` only if the control results justify topology-aware assignment.
- Update: `docs/performance/libtorrent-parity-20261201.md`

**Interfaces:**
- No new interface is approved before Tasks 1-5 pass their benchmark gates.
- Endgame may be enabled only when the normal request queue cannot be filled from unowned blocks, not solely from a remaining-byte threshold.
- Super Seeding remains opt-in and must beat normal seeding on completion time or a separately declared waste/fairness objective.

- [ ] **Step 1: Run an Endgame ablation**

Compare disabled, current bounded endgame, and libtorrent-style no-free-block endgame after per-request snubbing is active.

- [ ] **Step 2: Run a Super Seeding ablation**

Compare normal seeding, current Super Seeding, and assignment order randomized across minimum-availability pieces.

- [ ] **Step 3: Record the decision**

Update the parity report with one of `enable`, `keep opt-in`, or `remove from speed path` for each feature and the exact supporting metrics.

- [ ] **Step 4: Commit documentation and only the winning code**

```bash
git add docs/performance/libtorrent-parity-20261201.md
git commit -m "docs(perf): record endgame and super-seeding decisions"
```

## Final Verification

- [ ] Run `go test -p=1 -vet=off -count=1 -timeout=180s .` in `D:\project\torrent`.
- [ ] Run focused race tests on devbox for request scheduling, choker, and timeout paths.
- [ ] Run five libtorrent-reference and five candidate runs with identical scenario inputs.
- [ ] Confirm `t100 <= 1.05 * libtorrent t100`, five-of-five success, and no more than 2% upload-ratio regression.
- [ ] Run the BreezeAgent full-stack smoke test with the winning profile.
- [ ] Update `docs/performance/libtorrent-parity-20261201.md` with commit hashes and raw JSONL paths.

