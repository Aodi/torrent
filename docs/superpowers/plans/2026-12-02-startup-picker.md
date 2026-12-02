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

Files: `config.go`, `requesting.go`, `torrent.go`, `torrent-piece-request-order.go`, `peerconn.go`, `endgame.go`, `internal/request-strategy/{order.go,piece-request-order.go}`, `request-startup_test.go`。

- [ ] 先写启动/退出/重新进入、候选到堆、在途块/取消/重复 holder、ownership/readahead/urgent 回归；运行确认未实现时失败。
- [ ] 添加 `InitialPickerThreshold int` 和按片请求计数；排序使用独立 availability rank，保持真实 availability；跨阈值刷新已登记 key。
- [ ] 本机相关 Go 包通过，Linux focused race 通过，提交本地。

### Task 2: 基准与结论

Files: `benchmark/swarm-peer/main.go`, `benchmark/swarm-reference/{run.py,series.py,test_results.py,README.md}`, `docs/performance/libtorrent-parity-20261201.md`。

- [ ] 增加 `--initial-picker-threshold` 和仅右臂的参数、manifest/逐 peer 记录及 Python 契约测试。
- [ ] devbox smoke 后做 128 MiB×50 五组阈值 0/4 交替 A/B，同二进制其他参数一致。
- [ ] 以候选对 libtorrent 重复对照，参考默认配置实际留档；与历史基线分开。
- [ ] 中文记录配对结果、启动/传播证据、限制及下一步；清理本轮临时目录并本地提交。
