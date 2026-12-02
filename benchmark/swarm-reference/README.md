# 少 seed、多 leecher 对照

## 启动期 picker 消融

`--initial-picker-threshold 4` 仅配置 Go：完整片少于 4 时优先已有 partial（含在途 TCP 请求），新片按随机偏好而非稀缺度选择；达到阈值恢复原排序。默认 0，不与 `--prefer-partial` 合并开启。独立五组 A/B：

```bash
python3 benchmark/swarm-reference/series.py --name startup --pairs 5 \
  --left go --right go --right-initial-picker-threshold 4 -- \
  --go-peer "$LAB/swarm-peer" --go "$GO" --pipeline
```

当前 Go 与 libtorrent 对照时，公共参数可传 `--initial-picker-threshold 4 --pipeline`；这两个参数仅作用于 Go。libtorrent 仍使用自身默认值，真实 `initial_picker_threshold` / `prioritize_partial_pieces` 记在 manifest 的 `effective_engine_options`，不能把 `treatment` 的 Go 参数误当成 libtorrent 生效配置。两库的启动 partial 内部排序并非逐行复刻，本轮也不移植整片 affinity。

目标是解释热门种子的二次分发。`run.py` 为两库使用同一 `unique-pieces-v2` fixture、独立进程、启动屏障、环形候选图（每个 leecher 连接 seed，再连接后面 fanout 个 leecher，每两秒重注入）、连接/槽位/角色限速和共同结束信号。每个 piece 由带索引的 SHAKE-256 确定性生成，写入时检查完整 piece 内容无碰撞；SHA-256 在整个文件传输截止后执行。

此目录是库机制测试，不包括 BreezeHub、Chihaya、Agent finalize。产品路径仍用 BreezeAgent 的 `benchmark/swarm-lab`。参考 binding 固定使用 devbox 已安装的 libtorrent **2.0.8.0**；源码阅读另用 `D:\project\libtorrent` 的 RC_2_1，不混称同版本实测。

## 运行

在 devbox 的专用目录构建；工具链示例为本机已有缓存：

`$LAB/src` 是指定本地 Git 提交导出的临时快照，不是第二个开发仓库；每轮开始重新同步、结束后删除。推送不是准备快照的前提。例如在本地 Git Bash 的 torrent 仓库执行 `git archive <提交> | ssh devbox 'mkdir -p "$HOME/breeze-benchmark/src" && tar -x -C "$HOME/breeze-benchmark/src"'`。必须先确认 src 为空，不往旧快照叠加；结果归档位于 src 之外。

```bash
LAB="$HOME/breeze-benchmark"
GO=/tmp/breeze-swarm-lab/toolchain/go/bin/go
cd "$LAB/src"
GOWORK=off "$GO" build -o "$LAB/swarm-peer" ./benchmark/swarm-peer
python3 -m unittest discover -s benchmark/swarm-reference -v
python3 benchmark/swarm-reference/run.py --client go --go-peer "$LAB/swarm-peer" --go "$GO" --name go-01
python3 benchmark/swarm-reference/run.py --client libtorrent --name lt-01
python3 benchmark/swarm-reference/compare.py "$LAB/results/go-01" "$LAB/results/lt-01"
python3 benchmark/swarm-reference/series.py --name parity --pairs 5 -- \
  --go-peer "$LAB/swarm-peer" --go "$GO"
python3 benchmark/swarm-reference/analyze.py "$LAB/results/go-01" "$LAB/results/lt-01"
python3 benchmark/swarm-reference/summarize.py "$LAB/results" "$LAB/results/summary.json"
```

默认：128 MiB、4 MiB pieces、1 seed + 50 leecher、各 30 连接/16 槽、seed 上传 12,500,000 B/s、leecher 上传 2,500,000 B/s、下载不限速、240 秒超时。`--pipeline`、`--mode role-aware` 是 Go 消融；不修改产品默认配置。相同候选图不保证相同实际建连，实际 neighbors 随样本留档。两库 choker/缓冲/rate limiter 的内部策略不同，保留为被比较实现；这不是已对齐全部内部算法的实验。

真实包延迟放在私有 namespace，避免改变主机和 Docker 其他网络。`linux-netns.sh` 需要预授权的 `sudo -n`、`unshare`、`ip`、`tc`、`setpriv`、`ping`：

```bash
SWARM_DELAY_MS=25 SWARM_LOSS_PCT=0 bash benchmark/swarm-reference/linux-netns.sh \
  python3 benchmark/swarm-reference/run.py --client libtorrent --name lt-rtt-01
```

设置 lo MTU=1500、每方向 25 ms 延迟，保留 qdisc 与 ping 校准。这里是单机网络命名空间模型，仍不模拟分散主机资源/互联网拥塞；loss 是配置值，不等于实测 TCP 重传率。与 host-loopback 结果不混比。不要把这里的 lo 整形说成 Swarm Lab Docker bridge 整形。

## 数据与判据

完成 peer 的进程仍留在 swarm 中，不等于必须保留双方都已完成的连接。默认机制基准选择双方保留：Go `DropMutuallyCompletePeers=false`、libtorrent `close_redundant_connections=false`，并将 `completed_peer_connections=retain` 纳入场景身份。传 `--drop-mutually-complete-peers` 后两臂统一回收，并将 `drop` 纳入新场景 ID；512 MiB 起采用该生产生命周期。此前参考库使用默认 true 的归档仅作诊断，不能和修正后混成同一组。

每次独立归档 `manifest.json`（场景身份、binding/Go 版本、实际二进制摘要与 build info）、每 peer 配置、ready/complete/final、每秒 samples、主机 `/proc` 采样、日志与 `result.json`。同名归档拒绝覆盖；退出时只删除 `mkdtemp` 创建的运行目录，不删除历史结果。缺失/重复/异常 peer、超时与 SHA 错误都进入分母；有失败则百分位为 null，比较器拒绝给性能比例。启动失败也保留尝试记录。

`p25/p50/p75/t90/t100` 使用所有预期 leecher 的完成时刻，nearest-rank；失败时不取成功子集的 t100。报告总体 std/Gini。完成由 20 ms 检查发现，父进程每 200 ms 判定共同结束，最终快照另记实际 elapsed；共同结束后单独 SHA 的耗时不计入完成时刻。`run_elapsed_seconds` 含 SHA/收尾，`cutoff_seconds` 表示发出共同结束信号的时间。

较大的原始 peer 日志/配置/周期记录压缩为 `observations.tar.gz`，`analyze.py` 同时兼容旧的散文件和压缩记录。`series.py --right-go-peer PATH --left go --right go` 可对比两个实际二进制，仍须保证共同参数一致。编译与 race 检查不要与计时运行并发。

最终 heap partial 偏好用 `--prefer-partial` 单独启用（仅 Go、默认关闭，不是 partial 上限）。同一二进制消融：`series.py --name partial --pairs 5 --left go --right go --right-prefer-partial -- --go-peer "$LAB/swarm-peer" --go "$GO" --pipeline`。两臂均 pipeline on，只切换 partial 偏好，实际配置保存在 manifest 与逐 peer config。此开关不是 libtorrent 按压力启用的完整策略，也不启用整片下载。

`leecher_upload_before_completion/after_completion` 区分下载期与完成后中继；`leecher_raw_upload_share` 是 leecher 原始 payload 上传占比，含重传，不能冒充精确有效中继占比。完整完成且 SHA 正确时，`excess_payload_bytes` 为总下载 payload 超过所需数据的字节；Go wasted chunks 和 libtorrent redundant bytes 另存，不能直接等同。piece 首/二副本时间由每秒 bitfield 样本推导，误差约一个采样周期/副本；不等于首个有效中继块时间。

`analyze.py` 的 `startup` 从现有采样导出各 leecher 首个/第四个已校验 piece 和首次观察到 payload 上传的 p50/p90，约一秒分辨率，只使用共同 cutoff 之前的样本。每项同时保留 observed/expected，未观测到所有预期 peer 时百分位为 null，不取成功子集。首次 payload 上传包含冗余流量，不等于首次有效中继；少于四个 piece 的小 fixture 不会伪造第四个 piece 时间。

128 MiB×50 五轮用于筛选，交替 A/B 顺序；512 MiB×50 三轮用于整片/partial/I/O 改动；1 GiB×50 至少三轮用于里程碑。单次 3–5% 变化不决定默认值；短测不是大种 parity 证明。先报告成功率和失败，再报告配对差值、传播、流量及资源证据。

当前 `unique-pieces-v2` fixture 仍不是生产内容分布，但各完整 piece 内容互异，并检查生成时无碰撞。旧重复内容归档不覆盖重写，亦不与新 fixture 混成配对样本。512 MiB 命令：

```bash
python3 benchmark/swarm-reference/series.py --name startup-512 --pairs 3 \
  --left go --right go --right-initial-picker-threshold 4 -- \
  --go-peer "$LAB/swarm-peer" --go "$GO" --pipeline \
  --size $((512 << 20)) --timeout 600 --drop-mutually-complete-peers
```
