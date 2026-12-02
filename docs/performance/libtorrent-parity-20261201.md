# 二次分发效率：2026-12-01 修订

## 结论边界

本轮先修测量，再修有回归用例支持的问题。不修改 BreezeAgent 生产默认配置，不推送远端。历史 1 GiB×50 记录保留，但其发现、拓扑和统计窗口不同，不能把 587.86s / 489.51s 当纯库差距或差距上界。历史全栈单轮也不能排除 pipeline 在其他链路的收益。

参考实际使用 devbox libtorrent binding 2.0.8.0；代码对照阅读 `D:\project\libtorrent` 的 RC_2_1，不将二者混称同一实测版本。

## 已改进的测试

- 统一独立进程编排器在 `benchmark/swarm-reference`，Go peer 在 `benchmark/swarm-peer`。两臂共同 v1 fixture/屏障/候选图/限速/磁盘类型/完成后中继与结束信号。
- 归档实际二进制摘要、Go build info、binding 版本、runner 摘要、角色配置、逐 peer 终态与每秒 piece/partial/上传/邻居采样。失败进入分母，失败不报告有效 t100；共同结束后才进行外部 SHA。
- 分开下载期与完成后上传。leecher 原始上传占比不等于有效 relay 来源占比；每秒 bitfield 的首/二副本间隔不等于首个中继块时间。
- 聚合传播检查点统一按 **已校验 piece 字节** 计算，不能直接混用 Go BytesCompleted 与 libtorrent total_done 的 partial 语义。
- 私有 namespace 包级 netem 校准约 50.1ms RTT，不影响 devbox 其他服务。host loopback、netem 和 Docker 全栈是不同场景，不混比。
- Swarm Lab 的 reset 保留历史归档；每次成功/失败均有独立目录和预期 peer 分母，实际镜像身份必须匹配 build 清单。

## 代码复核

### 先修候选截断丢失分片偏好

`getDesiredRequestState` 使用有界候选集来降低每块处理成本，但上游树在 availability 相同时按 piece 编号扫描；每 torrent 的 `pieceRequestOrder` 随机偏好直到 heap 阶段才应用。初始 seed 拥有全部 piece，此时候选集可能只留下相同的前两个 piece，后续随机排序无法恢复已经丢弃的选择。

回归用例将偏好固定为倒序：旧代码仍选择 piece 0，而预期候选为 6/7，已实际复现失败。修复在候选树的 priority、partial、availability 之后加入稳定偏好，继续保留有界扫描；readahead 保持按编号顺序。补充 urgency/partial/rarity 优先级和 readahead 回归。

这与 libtorrent `request_blocks.cpp` / `piece_picker.cpp` 先按 piece 选择再填请求的思路一致，不是新增 super seeding。其收益须由统一对照测量，不能从单测推出。

### 已有优化的剩余差异

1. **逐请求 deadline**：目前按每个 holder 的 issue time 取消全部过期请求；libtorrent `peer_connection.cpp::snub_peer` 缩为一个请求窗口，并依据 piece 是否仍有自由块谨慎释放请求，且 tick 检查下载 quota。现实现仍缺本地下行限速与长 choke 后恢复的针对性故障验证；不能称完全对齐。优先补故障用例后再改策略。
2. **速率/ETA**：已有短窗估计、swarm fallback 与 opt-in pipeline；还缺 ETA 对实际交付误差、长 idle、异构限速和持续局部丢包的证据。逐块重新扫描 outstanding requests、steal 时重复计算 swarm 平均，需 profile 后决定是否缓存。
3. **role-aware choker**：已补 seed/leecher 映射和新人 optimistic 资格回归。下载贡献排序仍没有 piece utility，也没有 libtorrent 完整的速率/槽位自适应。实际邻居少于槽位时，改排名未必改变调度。
4. **整片与 partial cap**：现有全局 partial 优先排序不等于 fast-peer whole-piece affinity，也不等于 partial 上限。并且 `internal/request-strategy/order.go::pieceOrderLess` 在候选阶段考虑 Partial，`requesting.go::desiredPeerRequests.lessByValue` 的最终 heap 却没有 Partial 比较，最终还会按 availability/偏好重排；不能把候选树的 partial 优先误称为最终请求一定优先完成 partial。这是下一步需用“同窗内 partial 与新 piece 竞争”用例钉住的策略差异，尚不能据此认定当前性能根因。硬 cap 不能堵住唯一可用 peer 或高优先级流式请求。
5. **Endgame / Super Seeding**：保留 opt-in。健康大 swarm 无 timeout 不能否定恢复修复；大种尾段、扣住慢块、少量 seed 的条件尚需专门实验。减原始上传量不是完成更快的充分条件。

### 请求生命周期的修复与失败候选

- **watchdog 暂停后不能恢复**：`releasedTimer.Stop()` 会永久释放回调，而空队列是暂时状态。旧 stall 路径在空队列调用 Stop，后续 Reset 不再生效。新增 Pause 保留回调，连接关闭仍用 Stop；定时器回归及实际 TCP“已正常传块、随后扣住一个请求”用例覆盖。将实现换回 Stop 时，实际用例 5 秒内 timeout=0，修复后能超时取消并从健康 peer 完成。这是可靠性修复，不以健康 swarm 的 t100 为去留依据。
- **自适应窗口的连续补请求候选已撤回**：旧 `isLowOnRequests` 要等 outstanding 全部归零，窗口算大了也可能被一个慢块卡住。曾实现仅 pipeline on 且未 snub 时低于半窗补齐，实际 TCP 用例证明其余块可在扣住一块时继续传完。但五组 A/B 全部 t100 更慢，所以不保留这版行为与其 watermark 专用断言，真实扣块恢复测试仍覆盖 legacy/pipeline 两种模式。半窗并非 libtorrent 相同常数的对齐，不能因为局部故障恢复表现更好就绕过健康 swarm 的负向证据。

libtorrent 的 `src/request_blocks.cpp:75` 按 desired queue 减去 download/request queue 后补缺额；`:97` 按速率与 whole-piece threshold 选择连续块。`src/piece_picker.cpp:1974` 的 partial 限制实际是按 peer 数和约 32 MiB 块预算触发优先完成 partial，并关闭 whole-piece 偏好，**不是禁止开启新 piece 的硬上限**。后续应对齐这个自适应取舍，不照搬旧计划中“永远不超过 cap”的承诺。

## 验证记录

### 同口径独立进程基线

原始尝试：devbox `$HOME/breeze-benchmark/results/parity-20261201-{left,right}-{01..05}`，`parity-20261201-series.json` 保留交替执行顺序。left 为 Go 原库基线 `2d285a94` 加测试 harness（`d6f04e6e`，不含本轮三个请求修复），right 为 libtorrent binding 2.0.8.0。Go 实际二进制 SHA-256 为 `401ab27beb9b755150e1314639a3f7fd35ff4fc7fb457d0b33074e754663a549`；各归档保留原始 build info。

共同场景 ID：`04f96941ae2c8f520c86838be4cbf1168fff73e25100568545293f4b21ac33be`。128 MiB、4 MiB piece、1 seed + 50 leecher、环形 fanout 3、两秒重注入、30 连接/16 槽、seed 上传 12,500,000 B/s、leecher 上传 2,500,000 B/s、下载不限速、host loopback 无整形、完成后留在 swarm 中继。两臂启动前 seed 都实际校验；传输截止后 50 份文件全部 SHA-256 核对。

| 五轮中位数 | Go 基线 | libtorrent 2.0.8 |
| --- | ---: | ---: |
| 成功 / 预期 | 250 / 250 | 250 / 250 |
| p25 / p50 / p75（秒） | 104.88 / 113.50 / 119.66 | 74.49 / 77.85 / 82.35 |
| t90 / t100（秒） | 122.83 / 125.66 | 83.41 / 84.23 |
| 单轮完成时间 std（秒）/ Gini | 5.27 / 0.0271 | 4.44 / 0.0339 |
| leecher 原始上传占比 | 76.61% | 85.56% |
| swarm upload ratio | 1.00016 | 1.01270 |

这里每一列是各轮对应指标的中位数，不是把 250 个完成时刻混为一轮。逐组 right/left 比例的中位数：p50=0.67012、t90=0.67905、t100=0.66979，即参考库的配对 t100 低约 33.02%。Go 的五轮 t100 为 116.80、118.79、135.15、125.66、125.76 秒；参考库为 85.00、87.39、82.41、82.76、84.23 秒。差距不能归因于单一算法。

Go 采用 round-robin、1 秒轮转、2 optimistic、4-piece quota；参考库保留其实际默认内部策略。Go 每进程 `GOMAXPROCS=1`，libtorrent 保留其线程池，不能声称线程数完全相同。两者内部 choker/request/缓冲与 token bucket 不强制相同，这些是被测实现的一部分，不能声称所有算法参数已归一。原始字节统计和上传窗口已统一，但不等于精准的 useful relay 来源归因。当前 payload 为确定性重复模式的合成文件，不代表生产内容分布或缓存行为；大种验收应改用分片内容互异的 fixture，再生成新的场景 ID。

### 单轮探索，不用于默认值决策

- `go-baseline-01` / `lt-baseline-01` 为五组基线前的流程探索，t100 分别 126.93 / 81.42 秒。
- `go-pipeline-01` 使用旧 refill / 旧 watchdog，t100 122.55 秒，不拿它冒充新修复的对照。
- `diversity-diagnostic`（`2f49d034`）t100 125.14 秒：候选偏好错误已修复，但单轮未观察到整体完成加速，不能声称分片多样性优化已取得性能收益。
- `refill-diagnostic`（`3d874ffc`，pipeline on）t100 114.15 秒、50/50 正确。没有同时期单变量对照，故只用于决定继续配对测试，不能与旧五轮中位数直接相减当作收益。

另有 `smoke-go`、`smoke-lt` 的 8 MiB×3 全完成，以及 `intentional-timeout` 的 0/3 / t100=null；Swarm Lab 启动失败归档含 3/3 失败并经 reset 后保留。这些是流程/失败处理回归，不是速度样本。

### 单变量连续补请求 A/B

执行目录前缀 `refill-20261201`，left=`21b9d67f`，right=`3d874ffc`。两臂均包含分片偏好与 watchdog 修复、均 pipeline on，只改变低水位补请求。仍是上面的无整形共同 fixture；双方 250/250 文件正确。

| 五组中位数 | 对照：空队列才补 | 候选：半窗低水位补 |
| --- | ---: | ---: |
| p25 / p50 / p75（秒） | 82.58 / 91.12 / 96.34 | 87.14 / 92.76 / 103.69 |
| t90 / t100（秒） | 101.64 / 103.98 | 111.09 / 120.94 |
| 单轮 std（秒）/ Gini | 9.98 / 0.0616 | 11.41 / 0.0684 |

逐组 t100（对照 → 候选）：113.68→122.26、103.18→119.20、105.30→120.94、103.98→110.69、100.95→123.09 秒。配对比例中位数：p50 **+3.04%**、t90 **+5.93%**、t100 **+14.85%**。这是稳定负向信号，撤回该候选，不进入 512 MiB 放大，更不修改生产默认值。两列 t100 中位数的比例与配对比例不是同一个统计量，不混用。

这也说明诊断轮 114.15 秒不能拿来与老基线 125.66 秒直接相减宣称优化。新对照包含多个请求修复且 pipeline on，旧基线为 pipeline off；它们不是单变量关系。失败候选保留在历史提交 `3d874ffc` 和全部原始样本中，后续若重做连续填充，必须单独限制 stealing/调度开销并重新通过同口径门禁。

### 50 ms RTT 链路诊断

`rtt-parity-20261201-{left,right}-01` 是一组、不是五组验收。left 为 `21b9d67f` / pipeline on，right 为 libtorrent 2.0.8；CLI 的 pipeline 参数只作用于 Go，不表示参考库启用了 Go 实验策略。场景使用私有 network namespace、lo MTU=1500、每方向 netem delay 25 ms、配置 loss=0。ping 实测 RTT 约 50.1 ms；最终 qdisc 分别记录约 7093/7115 MB、540/501 万包、drops=0，确认本次 payload 确实经过整形，不只是 ping 校准。

双方 50/50 SHA 正确。p25/p50/p75：Go **83.27/87.08/98.80 秒**，参考库 **79.16/80.37/82.26 秒**；t90/t100 为 **105.31/108.68** 对 **84.58/86.73 秒**。参考库单次 t100 低约 20.19%，但这不等于五组统计结论。原始 leecher 上传占比 80.10% 对 85.48%，upload ratio 1.00162 对 1.00867。没有运行 1% loss，不写成“RTT/丢包门禁已通过”；此处不是 Docker bridge 整形。

另一次同名启动被归档目录防覆盖检查拒绝，未产生第二份 payload；这不是一个 swarm 超时样本。已补上 series 在启动第一臂前原子创建 ledger，防止并发同名启动覆盖活动系列摘要。

### 传播证据与下一项优先级

以下为五轮各自达到全体已校验 piece 字节进度的时间，再取中位数；这是聚合下载进度，不是“10% 的人完成”。每秒采样约 1 秒分辨率。

| 全体已校验进度 | 旧 Go 基线 | libtorrent 基线 | 当前修复组合 / pipeline on 对照 | 已撤回 refill 候选 |
| --- | ---: | ---: | ---: | ---: |
| 10% | 43 s | 23 s | 44 s | 46 s |
| 25% | 74 s | 33 s | 62 s | 66 s |
| 50% | 93 s | 50 s | 78 s | 83 s |
| 75% | 107 s | 66 s | 90 s | 96 s |
| 90% | 117 s | 75 s | 99 s | 108 s |

旧 Go 在 10% 检查点的完整 unique piece 中位数 16/32，参考库 18/32；当前组合为 32/32，但同期原始 leecher 上传占比仍仅约 37.5%，参考库约 74.8%。这说明“早些覆盖全部 piece”不等于“多数 leecher 很早就形成有用上传能力”，也不能因为第一份完整 torrent 出现就认为分发问题解决。

旧 Go 在 50% 时 partial 总数中位数 274，参考库 215；当前组合为 323。Go 与参考库的 partial API 状态边界不完全相同，这些计数是线索，不是逐字节等价证据。half-window 候选在 25% 时 partial 为 298，对照 257，后段又偏慢；这支持优先检查片内完成与有效中继，但不能据此直接断言碎片化、stealing 或 choker 哪一个是根因。

host active CPU 五轮中位数约 Go 29.6%、参考库 26.3%；iowait 约 0.85% / 2.26%。这些主机均值不能排除单核、锁、hash 或单个 peer 的等待。原始每进程 `/proc` 样本保留，尚无 disk-read-wait / writer-duration 的直接插桩，不以低主机均值声称已排除 I/O。

因此下一项只验证一个假设：**在不伤害流式优先级、稀有来源和吞吐的前提下，更快形成可服务完整 piece**。先写最终 heap 的 partial/新 piece 竞争回归，再设计 opt-in 的 whole-piece affinity 与 torrent 级 partial 软预算；同时记录实际有用上传邻居与空槽原因。不得把固定 partial 硬上限和整片下载同时开启后再猜是哪一个起作用。

### 正确性验证

Windows：撤回候选后的 `go test -p=1 -count=1 -timeout=180s . ./internal/request-strategy` 通过（root 约 39 秒）；Python 结果契约 10 例通过，覆盖启动失败、缺失/重复 ID、无效百分位、混场景拒比、压缩观察记录、启动即保留系列 ledger 和旧格式拒绝猜测 cutoff。Linux：撤回后的请求 deadline/pipeline、候选排序、timer 与角色 choker focused `go test -race` 通过。首次 race 报告是新增测试误用 Client 读锁读取 torrent 域计数，已改为互斥锁后重跑通过，不隐去首次失败。

每轮下载目录自动删除，完整原始 peer 配置、日志、周期样本收纳为 `observations.tar.gz`；小型 JSON 和结论文档便于定位尝试，不把上千个采样小文件提交到仓库。

### 归档与环境整理

仓库汇总为 `docs/performance/libtorrent-parity-20261201.json`，收录 30 个独立进程尝试的 manifest、结果、传播检查点及三个系列 ledger；不合并成单一胜负数字。另有 Swarm Lab 故意启动失败回归保留在 devbox `results/swarm-lab-failure-test`。`benchmark/swarm-reference/summarize.py` 可从原始归档重建，不手写数值汇总。

devbox 统一入口为 `$HOME/breeze-benchmark`：`scripts/` 保留库机制脚本和 `swarm-lab/` 完整编排，`results/` 保留 JSON、fixture 元数据和压缩原始记录，`runtime/` 为空。旧 LT smoke 的结果、旧 choker/pipeline 日志集中归档；本轮临时源码、peer 二进制、传输 tar 和旧试验 payload 清理。已有 Swarm Lab toolchain/cache 保留用于复用，不删除其他服务或 Docker 镜像。未改 Agent 依赖与生产默认，所有提交仅在本地。

## 后续顺序

1. 本轮 refill 对照与一次 RTT 诊断已经完成；下一项从最终 heap 的 partial/新 piece 竞争回归开始，结合传播检查点验证策略，不从单轮 t100 选默认值。
2. 若仍有明显“收到很多字节但迟迟没有完整可服务 piece”，下一项是 opt-in 的速率感知 whole-piece affinity + torrent 级 partial 字节/连接软预算。先保留流式优先级、唯一可用来源和空窗回退；用同配置消融验证，不同时调连接/槽位。
3. 用 512 MiB×50 三组检查随数据量放大的效果，再以 1 GiB×50 至少三组做里程碑；使用内容互异的 piece，先确认双方流量守恒和 SHA，再谈 parity。
4. 补齐精确来源中继与 slot/request 空闲原因、RTT/loss/异构与 churn；产品路径要补任务/发现/finalize 事件和真实容器带宽整形。目前仍不宣称生产 parity。
5. Endgame / Super Seeding 单列实验，继续 opt-in，不抢占完整 piece 扩散与稳定互传路径的优化优先级。

## 2026-12-02：最终请求堆 partial 偏好消融

本节是上述后续顺序的第一项，不改 Agent、不推送、不同时启用 whole-piece 或 partial 预算。候选提交 `4cecb5d8` 基于 `c7b08970`；公开开关 `ClientConfig.PreferPartialPieces` 默认关闭，只改变最终请求堆中同优先级的 partial/新 piece 排序。已有请求、未占用块优先、stealing 条件、readahead 顺序及 webseed 逆向协调保持原逻辑；peer 没有 partial 时仍可请求新 piece。

### 对照源码与可证伪假设

- 本地 libtorrent RC_2_1 `src/piece_picker.cpp:1974` 在 partial 数超过 peer 数的 1.5 倍，或 partial 按完整分片大小折算超过约 32 MiB 时，设置 `prioritize_partials` 并取消整片偏好。这是软预算触发的策略，不是禁止开启新分片。
- 同文件 `:1919` 的 partial 排序先比较稀有度，同稀有度再比较 `finished + writing + requested`；`src/request_blocks.cpp:97` 的整片偏好则由 peer 速率与时间阈值决定。
- 继续追到 `src/peer_connection.cpp:914`，非顺序下载在完整 piece 数少于 `initial_picker_threshold` 时先随机选片并启用 `prioritize_partials`，之后才恢复 rarest-first。`src/settings_pack.cpp:252` 的本地源码默认值为 4；全程 `prioritize_partial_pieces` 默认 false（`:151`）。因此“启动期尽快形成上传能力”和“压力过大时收敛 partial”是两个不同触发条件，不能只看 `pick_pieces` 的压力分支。本地阅读为 RC_2_1，不把该源码阈值冒充本轮对照的实测新参数。
- Go 当前 `piecePartiallyDownloaded` 依据已收到的 dirty 块，候选树用 `Partial` 布尔值，但最终 heap 原先忽略它。这是可复现的两阶段排序差异，不足以证明生产瓶颈；Go 的 partial 含义也不等于 libtorrent downloading queue。
- 本轮只验证“保持候选 partial 偏好能否更快形成可中继完整 piece”，并不声称照搬了 libtorrent 的动态策略。若负收益则撤回本轮策略，不以单测通过强行保留性能候选。

### 正确性与实验条件

新增 `request-partial_test.go`：原实现明确失败于 partial/新 piece 偏好、稀有度竞争和实际 candidate-to-heap 路径；实现后连续五轮通过，同时覆盖关闭、urgency、readahead、ownership 和无 partial 来源回退。首次试写测试曾因手工 holder 状态未在清理前移除而导致 cleanup panic，修正测试清理后再确认预期断言失败，不将该测试构造错误计为产品故障。

Windows 三个相关 Go 包全测通过（root 约 39 秒），Python 结果契约 11 例通过；Linux Go 1.27.4 focused race 三轮通过，8 MiB×3 独立进程 smoke 全部 SHA 正确。普通 `go vet` 仍报告既有文件的 unkeyed composite literal；`go vet -composites=false . ./benchmark/swarm-peer` 通过，不把既有警告冒充本轮回归或静默修复无关代码。

五组 A/B 使用同一 Linux 二进制（SHA-256 `532f5ba3e2971d15d7913757132bf8ce8d8e198258ebd23e70d1171fc729efdb`），两臂均 pipeline on；left 的 partial 开关关闭，right 开启。场景仍为 128 MiB×50、4 MiB piece、host loopback、原角色限速/候选图/30 连接/16 槽，交替顺序。Endgame、Super Seeding 均未开启，seed choker 仍 round-robin。沿用旧重复内容 fixture 仅用于单变量筛选，不能替代内容互异的 512 MiB/1 GiB 验收。

执行入口：`series.py --name partial-20261202 --pairs 5 --left go --right go --right-prefer-partial -- --go-peer <binary> --go <toolchain> --pipeline`。逐轮结果位于 devbox `$HOME/breeze-benchmark/results/partial-20261202-{left,right}-{01..05}`；两臂实际 treatment 与二进制身份均落盘。本轮不混用旧 Go/LT 五轮推算新增收益，未复测的 libtorrent 成绩只保留历史参考。

### 五组结果与决定

两臂均 250/250 成功且 SHA 正确；同一二进制和同一场景 ID 已从 manifest 再核对，唯一 treatment 差异为 `prefer_partial`。下表为每轮指标再取中位数，右侧变化则是每组 right/left 比例的中位数，不将两种统计量混用。

| 指标 | 关闭 | 开启 | 配对变化中位数 |
| --- | ---: | ---: | ---: |
| p25 | 83.12 s | 88.22 s | +6.13% |
| p50 | 92.41 s | 91.78 s | -4.32% |
| p75 | 99.65 s | 97.27 s | -2.38% |
| t90 | 105.47 s | 101.76 s | -5.75% |
| t100 | 113.93 s | 105.68 s | -7.30% |
| 单轮 std / Gini | 10.67 s / 0.0675 | 6.79 s / 0.0405 | 不作为独立速度收益 |
| leecher 原始上传占比 | 80.28% | 80.33% | 基本相同 |
| swarm upload ratio | 1.000049 | 1.000037 | 两者额外 payload 都很低 |

逐组 t100（关闭 → 开启）：113.93→105.61、105.91→108.06、114.38→105.68、101.94→117.29、114.28→103.07 秒。三组改善、两组退化，其中第四组退化约 15.05%；不能称稳定提速或决定默认开启，也没有证明统计显著性。

| 全体已校验进度 | 关闭到达时间 / partial 总数 | 开启到达时间 / partial 总数 |
| --- | ---: | ---: |
| 10% | 44 s / 131 | 44 s / 76 |
| 25% | 62 s / 236 | 59 s / 153 |
| 50% | 79 s / 270 | 74 s / 198 |
| 75% | 93 s / 180 | 88 s / 137 |
| 90% | 103 s / 95 | 97 s / 63 |

partial 确实收敛，中后段传播有所改善，但最早 10% 没有改善。新增纯离线 `analyze.py::startup_metrics` 保留 expected/observed，使用 cutoff 前每秒样本与 nearest-rank 百分位；少一个 peer 观测就不报该项百分位。每轮启动指标 p50 再取中位数：首个已校验 piece 24.28→23.30 秒，第四个 49.57→48.64 秒，首次观察到 payload 上传 41.47→44.55 秒。首个上传可能包含冗余，不能冒充首次有效转发，但至少本轮没有提供“更早启动中继”的正向证据。新增失败分母测试后，本机与 Linux Python 契约共 12 例通过。

**决定**：保留默认关闭的实验开关用于后续消融，不升级成默认修复；本轮不进入 512 MiB 或 1 GiB 长测。下一项先验证 libtorrent 的启动期 picker：少量完整 piece 前尽快形成可服务分片，之后恢复 rarest-first；将它与全程 partial 优先分开，且必须同时观察首片、首次上传、p25 和尾段。随后再考虑速率感知整片 affinity 与 partial 字节/连接软预算，不能把本轮差异称为 libtorrent 完整实现缺陷的全部修复。

结果汇总 `docs/performance/libtorrent-partial-20261202.json` 由脚本生成，包含十个正式臂、一个独立 smoke、系列 ledger、传播与启动指标，另存分析器摘要；原始归档保留在 devbox。所有 payload 和本轮临时源码/二进制已删除，`runtime/` 再次为空，无本轮遗留进程。未改 Agent、未 push；本次不重跑 libtorrent，因此不声称缩小到某个新的 parity 比例。

## 2026-12-02：启动期 picker 独立消融

实现提交 `f2f9afe8`，基于 `150b2981`。`ClientConfig.InitialPickerThreshold` 默认为 0，非正值不启用；实验取 4。每个 torrent 已校验完整片少于阈值时，非 readahead 的候选和最终堆优先 partial，新片使用已有每 torrent 随机偏好，暂不按稀缺度排序。达到阈值恢复原逻辑，完整片丢失跌回阈值以下也会重新进入。与上一节全程 `PreferPartialPieces` 是独立实验，本轮该开关关闭。

真实 availability 单独保留，不用清零实际副本计数来伪造随机选择。跨阈值只刷新本 torrent 已登记的排序 key，兼容存储初始化尚未登记全部 piece 的时机；共享树用确定的单项 availability rank 比较，避免两两比较条件导致非传递排序。最终堆仍先处理 urgency、请求归属、free/steal 及 webseed 分支。

partial 除 dirty 块外，还包含已有 TCP 请求；按片计数唯一在途块，不扫描整个 request map。重复 holder 不重复计数，最后 holder 取消或断连才释放。实际收块路径在写入前已置 dirty，因此写入等待不遗漏；下载全部块、校验队列与失败重试仍沿用现有生命周期。该计数也在正常阶段维护，以支持重新进入启动期。

参考本地 RC_2_1 `peer_connection.cpp:915` 与 `piece_picker.cpp:2018`：启动阶段启用 partial、但不启用 rarest-first；partial 的“稀缺度/完成度”排序只在另一个 rarest-first 分支执行，不应误套进启动分支。我们复用稳定随机排列，libtorrent 新片分支使用随机扫描起点，启动 partial 遍历顺序也不完全相同；本轮对齐的是启动策略，不是逐行移植，更没有同时移植 whole-piece、partial 压力预算或 choker。devbox libtorrent **2.0.8.0** 的实际默认 `initial_picker_threshold=4`、`prioritize_partial_pieces=false`、`whole_pieces_threshold=20` 已核实并写入 manifest。

### 正确性验证

Windows `go test -p=1 . ./internal/peer-wire ./internal/request-strategy ./benchmark/swarm-peer -count=1 -timeout=180s` 通过（root 30.663s）；新增/相关排序回归连续五轮通过，Python 契约 13 项通过，`go vet -composites=false . ./benchmark/swarm-peer` 通过。新增配置前启动回归编译失败；测试构造的 active conn / message writer 初始化错误修正后重跑，不计为产品问题。

Linux Go 1.27.4 focused race 三轮通过，覆盖 startup/partial、候选偏好及部分已有恢复回归；Python 13 项通过。16 MiB×4 smoke 全部完成且 SHA 正确。核心回归覆盖启动到正常及反向切换、真实 availability 保留、重复/最后 holder、取消/断连、无 partial 来源回退、urgency/readahead/ownership；未用单测通过代替吞吐收益。

### 五组启动期 A/B

场景为 128 MiB×50、4 MiB piece、1 seed、ring fanout 3/两秒重注入、每 peer 30 连接/16 槽、seed 上传 12,500,000 B/s、leecher 上传 2,500,000 B/s、下载不限速、host loopback 无整形、Go 每进程 GOMAXPROCS=1。两臂 pipeline on、全程 partial off，Endgame/Super Seeding off，choker round-robin；只切换启动阈值 0/4。共同启动/结束、完成后继续中继、结束后 SHA 与旧统一 runner 一致。临时下载目录每轮自动清理。

执行：`series.py --name startup-20261202 --pairs 5 --left go --right go --right-initial-picker-threshold 4 -- --go-peer <binary> --go <toolchain> --pipeline`。十臂均使用 SHA-256 `926a4a2422d0bedfcd6ca20cf920a9cef41d38a4a99a38cd3c66981c1f169baf` 的同一二进制、场景 ID `04f96941ae2c8f520c86838be4cbf1168fff73e25100568545293f4b21ac33be`。归档名为 devbox `$HOME/breeze-benchmark/results/startup-20261202-{left,right}-{01..05}`。

双方各 **250/250 成功且 SHA 正确**，五组 t100 全部改善。表中时间为各臂五轮中位数，变化为每组 right/left 比例的中位数，两者不是同一种统计量。

| 指标 | 阈值 0 | 阈值 4 | 配对变化中位数 |
| --- | ---: | ---: | ---: |
| p25 | 84.60 s | 69.81 s | -17.08% |
| p50 | 93.04 s | 72.11 s | -22.56% |
| p75 | 101.55 s | 77.04 s | -24.13% |
| t90 | 105.00 s | 81.01 s | -22.85% |
| t100 | 108.67 s | 81.91 s | -24.47% |
| 单轮 std / Gini | 12.03 s / 0.07384 | 5.07 s / 0.03821 | 离散度同步降低 |
| leecher 原始上传占比 | 80.27% | 84.75% | 含冗余，不等于精确有效中继 |
| swarm upload ratio | 1.000061 | 1.000071 | 浪费都很低，并非靠降低重复 payload 提速 |

逐组 t100（关闭 → 开启）：108.67→82.08、109.56→85.33、107.25→78.09、108.91→80.16、106.78→81.91 秒。五组完成时间中位数之外仍保留所有尝试与每组配对比例；不将五组正向说成已证明统计显著性或生产收益。

每轮启动指标 p50 再取五轮中位数，所有预期 leecher 都有观测：首个已校验 piece **28.32→11.16 s**，第四个 **52.56→19.22 s**，首次观察到 payload 上传 **43.61→12.14 s**。采样约一秒分辨率；首次原始 payload 不冒充首次有效中继块。全体已校验字节进度达到 10%/25%/50%/75%/90% 的时间分别为 **44/64/80/94/102 s → 19/41/58/70/76 s**。

这轮改进不仅出现在尾部，启动和 p25 也改善，且完成前 leecher 上传量中位数约 **4.38→5.26 GB**（十进制、同共同窗口、原始 payload）。证据支持更早形成 leecher 交换能力，不只是 seed 少传或减少浪费；但尚未逐块标记有效中继来源，不能给出精确因果份额。本轮验证的是启动期组合策略，未拆分“忽略稀缺度”“partial 优先”“在途 partial 识别”各自的贡献。

host active CPU 比例中位数约 **29.36%→35.28%**，并非资源占用处处下降；较高瞬时利用率与更早并行传输相容，但没有单 peer 锁/读写等待的直接归因，不据此排除 CPU 或 I/O 瓶颈。正常阶段仍沿用原排序，这不是全程 partial 收敛或大文件效率已经解决的证明。

### 参考对照的口径修正

先运行的 `startup-parity-20261202` 三组双方各 150/150 正确：Go / libtorrent 的 p50 中位数为 70.11 / 77.52 s，t100 为 90.30 / 82.78 s；逐组 t100 为 84.59/83.22、91.67/82.15、90.30/82.78 s。Go 首片更早、p50 更低，但尾部波动较大，不能用第一组接近就声称追平，也不能用五组 A/B 中 81.91 s 的中位数替换这三组的 Go 数据。

复核发现：Go benchmark 固定 `DropMutuallyCompletePeers=false`，参考库此前沿用 `close_redundant_connections=true` 默认值。二者对已完成 peer 连接的回收策略不同；BreezeAgent `internal/torrent/manager.go` 当前生产设置反而是 true。**完成 peer 留在进程中继续中继，不等于必须保留双方都已完成的连接。** 原三组仅保留为诊断，不当成严格对齐后的纯库差距；也没有证据认定该项就是尾部慢的根因。

本地 harness 修正提交 `7836e26b` 让 libtorrent 明确设置 false，与 Go 基准一致；两臂生效设置进入 manifest，并新增场景字段 `completed_peer_connections=retain`，旧场景结果不混入新组。Go 二进制及启动策略不变、不重调连接/槽位/限速，不改 Agent。新增 Python 契约检查参考 worker 真实 session 入参，Windows/Linux 14 项通过。修正后单独以 `startup-retain-parity-20261202` 重跑三组；生产回收策略 true 的场景仍需另行验证。

五组启动 A/B 的两臂从始至终均为 false，内部对照仍然成立；新增身份字段只是阻止未来把两种连接生命周期混成同一场景，不重写已有归档。

### 修正后的 libtorrent 对照

`startup-retain-parity-20261202` 三组交替运行，双方各 **150/150 完成且 SHA 正确**。新场景 ID 为 `331f5b3051c597825260cad70e04b90d8c0791d6c804f347a83acd45a8299f8e`，双方明确保留已完成连接，Go 仍使用原二进制。除这项连接生命周期对齐，choker、whole-piece、内部 Endgame 和队列/缓冲算法仍属于被比较实现，不能称为所有内部算法一致的实验；Go 的 Endgame/Super Seeding 继续关闭。

执行：`series.py --name startup-retain-parity-20261202 --pairs 3 --left go --right libtorrent -- --go-peer <binary> --go <toolchain> --pipeline --initial-picker-threshold 4`。CLI 的 pipeline/启动阈值只配置 Go，libtorrent 的实际阈值 4 来自自身默认，生效设置见 manifest。

下表仍分别报告各臂中位数与逐组 Go/LT 比例中位数；正号表示 Go 耗时更多，负号表示 Go 更快。

| 指标 | Go 启动策略 | libtorrent 2.0.8 | 配对 Go 相对 LT |
| --- | ---: | ---: | ---: |
| p25 | 65.50 s | 75.90 s | -11.20% |
| p50 | 71.38 s | 80.36 s | -11.41% |
| p75 | 79.22 s | 83.35 s | -5.33% |
| t90 | 85.86 s | 84.74 s | +0.87% |
| t100 | 90.24 s | 87.76 s | +2.71% |
| 单轮 std / Gini | 9.61 s / 0.07561 | 6.01 s / 0.04105 | Go 尾部离散度仍较高 |
| leecher 原始上传占比 | 83.19% | 85.76% | 不能当成精确有效中继 |
| swarm upload ratio | 1.000083 | 1.014209 | Go 额外 payload 更低 |

逐组 t100（Go / LT）：81.43/84.88（-4.07%）、92.15/87.76（+5.00%）、90.24/87.86（+2.71%）。第二组精确比例约 +4.997%，与 5% 边界的距离远小于采样/轮次波动，不能靠小数位宣布严格门禁通过。Go 没有因这次对齐改变代码或配置，重跑中的 Go 波动不能归因于参考库设置修正。

启动指标 p50 的三轮中位数：首片 **11.14 / 13.21 s**、第四片 **19.24 / 23.32 s**、首次观察到上传 **11.14 / 14.22 s**（Go / LT）。但全体已校验进度 10%/25%/50%/75%/90% 到达时间为 **19/40/58/71/80 s / 23/33/49/65/76 s**：Go 最早一段较快，之后的传播进度仍落后。不能只看首片或 p50 就说整体分发已更高效，也不能据此直接判定 partial、choker 或 I/O 为根因。

主机 active CPU 比例中位数为 **32.92% / 25.29%**；这不是隔离后的每库 CPU 成本，但至少不支持“CPU 效率也已持平”的结论。当前改进解决了重要的启动延迟，正常阶段和尾部还需要归因。

### 决定与下一步

1. 保留独立 opt-in 的启动策略；五组受控 A/B 有一致收益，首片/首上传/p25 同步改善，不再只是单测或单轮 t100 的推测。**不改变 BreezeAgent 默认，也不声称生产已提速。**
2. 修正口径后三组完成时间接近 libtorrent，配对 t100 中位差约 +2.71%；样本只有三组、尾部仍波动、CPU 忙碌比例更高，尚不是完整 parity 验收。未对齐的原三组保留为诊断，不与新组混算。
3. 下一阶段先升级为各 piece 内容互异的 fixture，并明确双方连接回收策略（生产 Agent 为 true），用新场景身份验证 512 MiB×50 三组，再进入 1 GiB×50 至少三组。启动窗口在 4 MiB piece 下仅 16 MiB，不能把本轮 -24.47% 直接外推到大文件。
4. 继续记录正常阶段的片完成/请求年龄/空窗与慢 peer 邻居、hash/读写等待，优先解释为何 25%–90% 聚合进度仍落后，再分别消融速率感知 whole-piece 与 partial 软预算。当前 50% 检查点，启动 A/B 的 partial 中位数反而为 282→361；不能把减少 partial 数量当成唯一目标。Endgame 可在确认最后少量块等待主导尾部时单独验证，不与多个策略同时开启。

本轮汇总 `docs/performance/libtorrent-startup-20261202.json` 由现有 `summarize.py` 汇总后按三个本轮系列筛选，保留 **23 个尝试**（1 smoke、10 个 A/B 臂、6 个未对齐诊断臂、6 个修正后参考臂）及三个 ledger，包含 manifest、传播与启动指标、代码提交和二进制/分析器摘要；没有手工重写测量值。原始压缩样本与 JSON 位于 devbox `$HOME/breeze-benchmark/results`。

devbox 本轮临时源码、二进制、传输 tar 与每轮 payload 已清理，`runtime/` 为空；没有遗留本轮 peer/容器，未删除其他服务或工具链缓存。仅保留可复用脚本、结果和报告。实现/口径修正/结果分步本地提交，不 push，不改 Agent。另有本机工程外的传输快照 `C:\Users\Admin\tmp-codex-q\startup-20261202.tar`（约 7.5 MB）及首次失败用例 TempDir `C:\Users\Admin\AppData\Local\Temp\TestStartupPickerTransition1790905670`；清理命令被执行策略拒绝，未尝试绕过，二者未加入 Git。

## 2026-12-02：512 MiB 启动策略放大验证

为排除重复内容带来的缓存/哈希同构影响，fixture 升级为 `unique-pieces-v2`：每个 4 MiB piece 由带 piece 索引的 SHAKE-256 确定性生成，写入时对完整 piece 内容做碰撞检查；同场景每轮再次生成的结果与 SHA 一致。512 MiB 共 **128 个内容互异 piece**。连接生命周期增加统一 `drop/retain`，本组两臂都启用 `--drop-mutually-complete-peers`，与 BreezeAgent 当前 `DropMutuallyCompletePeers=true` 的生产行为一致。

正式场景 ID 为 `48d6dd50482a4edc5c2fc9d36dc804e3fd34ec580c29c88416d635f12943940b`：512 MiB、4 MiB piece、1 seed + 50 leecher、环形 fanout 3、每两秒重注入、30 连接/16 槽、seed 12,500,000 B/s、leecher 2,500,000 B/s、下载不限速、host loopback、共同启动/结束、双方保留进程直到结束但回收双方都已完成的连接。两臂 pipeline on、全程 partial off、Endgame/Super Seeding off，只切换 `InitialPickerThreshold=0/4`。超时最终定为 1,800 秒；此前 600 秒预算不足的第一臂已中止且没有终态结果，ledger 作为校准失败保留，不进入三组性能统计。

六臂均使用 SHA-256 `339e0d4ec43a19264ebdc68269656e1dac6ec45cec5cebd02066273490a8a0f1` 的同一 Go 二进制，实现提交 `f2f9afe8`，harness 提交 `594195cc`。双方各 **150/150 成功且全文件 SHA 正确**，正式系列无超时或失败。

| 指标 | 阈值 0 | 阈值 4 | 配对变化中位数 |
| --- | ---: | ---: | ---: |
| p25 | 488.10 s | 413.33 s | -16.33% |
| p50 | 507.39 s | 428.91 s | -15.98% |
| p75 | 520.23 s | 439.63 s | -15.49% |
| t90 | 526.31 s | 448.30 s | -14.82% |
| t100 | 529.06 s | 451.07 s | -14.29% |
| 单轮 std / Gini | 28.44 s / 0.03059 | 25.68 s / 0.03119 | 尾段均值改善；Gini 未改善 |
| seed 上传量 | 5.481 GB | 4.676 GB | seed 分发负担同步降低 |
| leecher 原始上传占比 | 79.59% | 82.59% | 含冗余，不等于有效中继占比 |
| swarm upload ratio | 1.000520 | 1.000523 | 并非靠明显增加 waste 换速度 |

逐组 t100（关闭 / 开启）：537.23/462.11（-13.98%）、522.61/447.93（-14.29%）、529.06/451.07（-14.75%）。与 128 MiB 的 -24.47% 相比，512 MiB 的比例收敛，说明启动优化没有被文件放大抹掉，但也不能把小文件收益直接按原比例外推。

每轮启动指标 p50 再取三轮中位数：首片 **25.31→15.17 s**，第四片 **62.77→35.48 s**，首次观察到上传 **100.04→22.26 s**。全体已校验字节达到 10%/25%/50%/75%/90% 的中位时间分别为 **205/345/401/462/502 s → 149/259/322/383/423 s**。收益从启动阶段持续到 90% 传播进度，不是只改善首片指标。

50% 检查点的 partial 总数中位数两臂都约 463，说明本轮并非简单靠减少 partial 数量完成；启动 partial 偏好主要改变了形成完整 piece 和开始互传的时间。host active CPU 中位数约 24.13%/25.99%，iowait 约 18.65%/20.20%；两者均未显著恶化，但 iowait 表明 50 路并发写入/校验仍是后续需单独归因的瓶颈，不能全部算作网络调度差异。

**决定**：启动策略在 128 MiB 五组和 512 MiB 三组上均有可重复收益，继续保留为默认关闭的候选；本轮不改变 Agent 默认，也不据此宣称生产提速。下一验收为 1 GiB × 50 至少三组，仍使用互异 piece、生产连接生命周期、同二进制单变量消融；若启动收益进一步收敛，仍可保留，但后续优化重点应转向正常阶段与尾段的 I/O、请求空窗和上传槽归因。

汇总保存在 `docs/performance/libtorrent-startup-512-20261202.json`，包含 1 个 smoke、6 个正式臂与两个系列 ledger；600 秒中止目录没有 `result.json`，因此只作为校准 ledger 保留而不伪造性能值。devbox 临时源码、二进制、传输目录已清理，`runtime/` 为空。本机传输快照 `C:\Users\Admin\tmp-codex-q\startup-512-594195cc.tar` 仍待清理，简单删除命令被执行策略拒绝，未绕过策略。

## 2026-12-02：1 GiB 里程碑验收

1 GiB 使用 `unique-pieces-v2`，共 **256 个内容互异 piece**；两臂均采用生产连接生命周期 `drop`。场景 ID 为 `07a6517302980591f9d1d936cd29d796533aa6f6ad44e8541b69ce458dd614d0`：1 seed + 50 leecher、4 MiB piece、round-robin choker 1 秒轮转、2 optimistic/4-piece quota、30 连接/16 槽、seed 12,500,000 B/s、leecher 2,500,000 B/s、下载不限速、host loopback、环形 fanout 3、两秒重注入。两臂 pipeline on、全程 partial off、Endgame/Super Seeding off，只切换 `InitialPickerThreshold=0/4`。

六臂使用同一二进制 SHA-256 `6bc158081fe5ecb3cb2aedc6167e93fcdaa8e809eee4ae26ccb7f97c57bd98a2`，实现提交 `f2f9afe8`、harness 提交 `594195cc`。两臂各 **150/150 成功且全文件 SHA 正确**，无超时、缺失或异常 peer。

| 指标 | 阈值 0 | 阈值 4 | 配对变化中位数 |
| --- | ---: | ---: | ---: |
| p25 | 1060.15 s | 940.73 s | -10.23% |
| p50 | 1106.45 s | 969.85 s | -11.69% |
| p75 | 1139.54 s | 982.07 s | -12.89% |
| t90 | 1154.95 s | 989.73 s | -13.71% |
| t100 | 1169.64 s | 995.06 s | -14.93% |
| 单轮 std / Gini | 63.42 s / 0.02872 | 37.32 s / 0.02072 | 尾段离散度同步降低 |
| seed 上传量 | 11.003 GB | 8.663 GB | seed 分发负担下降 |
| leecher 原始上传占比 | 79.51% | 83.87% | 含冗余，不等于精确中继占比 |
| swarm upload ratio | 1.000282 | 1.000240 | 额外 payload 均很低 |

逐组 t100（关闭 / 开启）：1169.64/995.06（-14.93%）、1185.27/991.79（-16.33%）、1161.11/1008.87（-13.11%）。三组均改善，且 1 GiB 的配对中位收益 14.93% 与 512 MiB 的 14.29% 接近，没有继续收敛；128 MiB 的 24.47% 不能直接外推，但当前目标规模已复现收益。

每轮启动指标 p50 再取三轮中位数：首片 **25.31→16.22 s**，第四片 **78.85→46.59 s**，首次观察到上传 **184.18→52.62 s**。全体已校验字节达到 10%/25%/50%/75%/90% 的中位时间分别为 **417/727/861/1005/1094 s → 327/565/695/840/932 s**；收益从启动持续到里程碑传播进度。

host active CPU 中位数约 21.66%/22.67%，iowait 约 23.00%/28.14%。开启臂 iowait 更高，说明更快形成完成片和并发写入也提高了磁盘压力；本轮只能确认端到端收益，不能把时间差全部归因于网络调度，也不能把 iowait 升高视为回归，因为没有统一 I/O 起点的隔离实验。50% 检查点 partial 中位数为 432→467，进一步说明收益并非由简单压低 partial 数量产生。

**决定**：启动期 picker 在 128 MiB/512 MiB/1 GiB 三个规模上均有可重复收益，已满足进入 Agent 全栈候选验证的性能前置条件；仍保持默认关闭，先不改生产默认。下一阶段应在 BreezeAgent + Hub/Challenger 实际路径中做单变量全栈 A/B，确认启动、分发和完成时间收益未被 tracker、容器和 finalize 固定开销吞掉；在大文件内容生产化、RTT/丢包与默认策略确认前，不宣布生产已完成。

汇总保存在 `docs/performance/libtorrent-startup-1g-20261202.json`，包含 6 个正式臂、系列 ledger、manifest、传播/启动指标。devbox 的临时源码、二进制和每轮传输目录已清理，`runtime/` 为空。本机传输快照 `C:\Users\Admin\tmp-codex-q\startup-1g-174616de.tar` 因执行策略拒绝删除而保留，未加入 Git。
