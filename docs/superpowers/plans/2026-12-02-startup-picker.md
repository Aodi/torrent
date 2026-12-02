# Startup Picker Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 提前启动少 seed、多 leecher 的完整片交换，并用独立消融验证收益。

**Architecture:** torrent 完整片数决定启动模式；候选排序状态保存模式并与最终堆一致。按片计数跟踪唯一 TCP 请求，模式切换只刷新本 torrent。

**Tech Stack:** Go、Python unittest、devbox Linux、现有 swarm-reference。

**Spec:** `docs/performance/parity-design-20261201.md` 的启动期 picker 补充。

## Global Constraints

- 默认关闭，不改 BreezeAgent，不 push，不派生代理。
- 现有全程 partial 开关独立，实验不同时打开。
- 临时快照/二进制/payload 仅放 devbox HOME，结束清理；失败落盘。

## Review Focus

- 0/负阈值不启用；恢复已有 >=4 片跳过启动。
- 第四片完成与完整片丢失后重新进入均刷新候选，真实 availability 不被抹掉。
- partial 不可用时继续找新片，不引入硬 cap。
- 紧急度、readahead、请求归属和 webseed 最终堆分支不被覆盖。
- 重复 holder/取消/关闭不泄漏在途片状态；共享存储树保持确定全序。

### Task 1: 实现与回归

Files: `config.go`, `requesting.go`, `request-startup.go`, `torrent.go`, `torrent-piece-request-order.go`, `peerconn.go`, `endgame.go`, `internal/request-strategy/{order.go,piece-request-order.go}`, `request-startup_test.go`。

- [x] 先写启动/退出/重新进入、候选到堆回归，配置缺失时编译失败；补在途块/取消/重复 holder、ownership/readahead/urgent、断连和无 partial 来源回退回归。测试构造的 active conn / writer 初始化已修正，不计为产品故障。
- [x] 添加 `InitialPickerThreshold int` 和按片请求计数；排序使用独立 availability rank，保持真实 availability；跨阈值刷新已登记 key。
- [x] 本机相关 Go 包通过（root 30.663s），focused 五轮通过，Linux focused race 三轮通过；实现本地提交 `f2f9afe8`。

### Task 2: 基准与结论

Files: `benchmark/swarm-peer/main.go`, `benchmark/swarm-reference/{run.py,series.py,test_results.py,README.md}`, `docs/performance/libtorrent-parity-20261201.md`。

- [x] 增加 `--initial-picker-threshold` 和仅右臂的参数、manifest/逐 peer 记录及 Python 契约测试（13 项通过）；libtorrent 实际默认启动参数留档。16 MiB×4 smoke 通过。
- [x] devbox smoke 后做 128 MiB×50 五组阈值 0/4 交替 A/B，同二进制其他参数一致。双方 250/250 SHA 正确，五组均正向，配对 p50 -22.56%、t100 -24.47%；启动和 p25 也改善。
- [x] 以候选对 libtorrent 做三组交替对照，参考默认配置实际留档；与历史基线分开。不把五组消融与三组库间比较混成一个统计结论。
- [x] 复核发现参考库默认回收冗余连接、Go 基准保留。原三组保留为诊断；两臂统一保留，明确记录场景字段/生效配置，以新场景身份重跑三组。双方 150/150 SHA 正确，配对 Go/LT t100 +2.71%，但未宣布大种/生产 parity。不改 Agent 生产回收配置。
- [x] 中文记录配对结果、启动/传播证据、限制及下一步；23 个尝试与三个 ledger 归档；devbox runtime 为空，本地提交、不 push。本机工程外的传输 tar/失败测试 TempDir 清理被执行策略拒绝，已记录位置，未绕过。

### Task 3: 512 MiB 放大验证

- [x] fixture 升级为 `unique-pieces-v2`：每个 piece 使用带索引 SHAKE-256 确定性生成，写盘时校验完整 piece 内容无碰撞，并将模式写入场景身份。
- [x] 增加统一 `--drop-mutually-complete-peers`；Go/libtorrent 两臂采用同一完成连接生命周期，512 MiB 使用生产口径 `drop`。
- [x] 本机 Python 16 项与 Go benchmark 构建通过；devbox `drop` smoke 后运行 512 MiB×50 三组阈值 0/4 A/B。
- [x] 正式三组双方 150/150 SHA 正确。配对 p25/p50/p75/t90/t100 分别 -16.33%/-15.98%/-15.49%/-14.82%/-14.29%，启动与传播检查点同步改善。最初 600 秒校准臂因预算不足中止，ledger 保留但不进入统计。
- [x] 中文记录结果并决定进入 1 GiB 三组验收；清理 devbox runtime，本地提交结果 JSON 与报告。

### Task 4: 1 GiB 里程碑与全栈前置

- [x] 使用互异 piece、生产 drop 连接生命周期、同一二进制完成 1 GiB×50 三组阈值 0/4 A/B；两臂各 150/150 SHA 正确。
- [x] 全文件 t100 为 1169.64/1185.27/1161.11 s 对 995.06/991.79/1008.87 s；配对 p25/p50/t90/t100 改善 10.23%/11.69%/13.71%/14.93%，启动与 10%–90% 传播检查点同步改善。
- [x] 结论为“满足 Agent 全栈候选验证前置条件”，不修改生产默认；下一阶段先做 BreezeAgent + Hub/Challenger 单变量 A/B，再考虑默认配置和真实网络矩阵。
