# Swarm 优化审查问题修复与回归验证

## 范围

基于 `3999197c` 修复独立审查发现的请求/初始做种生命周期问题。不改 BreezeAgent 配置、不启用实验默认值、不调整连接/槽位参数。本次结果证明正确性回归通过，不代表大种吞吐已接近 libtorrent。

## 修复内容

1. **watchdog 队列排空后可重启**：本问题已由 `21b9d67f` 修复，使用 `releasedTimer.Pause()` 暂停而非永久 `Stop()`。本轮不重复修改实现，新增两次“排空—重填”的调用路径回归，并复跑既有 Pause/Stop、TCP 扣块恢复用例。
2. **super-seeding 租约冷却后自动恢复**：定时器不仅考虑 assignment 到期时间，也考虑有待分配 piece 时可用 peer 的冷却结束时间。冷却唤醒无须存在已超时 assignment，也执行 rebalance。每次重新安排计时都更新 generation，包括不需要新 timer 的情况，避免已触发的旧回调继续处理新状态。
3. **super-seeding 状态 getter 锁匹配**：公开 `SuperSeeding()` 使用 torrent domain 读锁，与消息处理路径中的状态修改互斥。新增持 domain 锁反复退出与公开 getter 并发读取的 race 回归。
4. **普通 block 不建立 holder map**：单 holder 仅保存 `peer/when`，实际出现 endgame duplicate 时通过已有 `addHolder` 延迟分配 map。回归覆盖 endgame 开/关、单 holder deadline、添加 duplicate、取消 primary 后提升 duplicate、最后一次取消清理状态。
5. **测试采样器锁修复**：扩大 Linux race 验证时发现 `collectSwarmCompletion` 用 Client 读锁读取会被 domain 模式修改的 partial/request 状态；改为 domain 读锁。本问题属于测试工具，不改变生产传输策略。

## 验证

修复前新回归确认：冷却后无 timer、重新安排未失效旧 generation、普通单 holder 提前建立 map 均失败。watchdog 实现在本轮开始前已经修复。

修复后：

```sh
GOWORK=off go test . -run 'Test(SuperSeedLeaseCooldown|SuperSeedReschedule|SuperSeedingStatusConcurrent|RequestSingleHolder|RequestWatchdogEmpty)' -count=5 -timeout=30s

GOWORK=off go test . ./internal/peer-wire ./internal/request-strategy -count=1 -timeout=120s

# Linux devbox，Go 1.27.0，CGO_ENABLED=1
GOWORK=off CGO_ENABLED=1 go test -race . \
  -run 'Test(SuperSeed|Request|Adaptive|Endgame|ReleasedTimer|SeedChoker|Replica)' \
  -count=3 -timeout=90s
```

以上全部通过。最后一次本机三包测试约41秒，Linux相关用例race三轮约20秒（不含编译）。`git diff --check` 通过。

Linux 验证使用独立快照和临时目录，没有使用/清理其他实验容器及目录；验证目录用后删除。未运行1 GiB×50长基准，不宣称新增吞吐收益。此前336 B/2 allocs每请求的审查微基准仅量化多余map成本；本次通过实际请求路径验证单 holder 不再建立map，未将该成本换算为产品速度提升。
