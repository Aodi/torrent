# 自适应启动选片：默认比例与缓存决策

分两轮：先用实时计算选比例，再固定策略比较实时计算与缓存。没有充分证据时，库保持 `ratio=0`，不缓存。以下是待执行方案，不是实测结果。

> 执行状态（2026-12-21）：已完成生产 profile（classic IO、`MaxAllocPeerRequestDataPerConn=16 MiB`、`MaxUnverifiedBytes=256 MiB`、`PieceHashers=8`、round-robin、stall 10s）下的库级与全栈验证。
> - pipeline 隔离（固定 ratio=0.5）：128 MiB / 4 MiB 片 2 对，pipeline 开 p50 `-4.2%` / `-6.6%`、t100 `-13.1%` / `-11.9%`；512 MiB / 4 MiB 片 1 对，p50 `-2.1%`、t100 `-3.3%`。
> - 512 MiB / 256 KiB 片（2048 片）ratio 对照 1 对：关闭 p50 364.5s / t100 379.7s，ratio=0.5 p50 194.8s / t100 208.2s（约 `-46.6%` / `-45.2%`）。
> - 128 MiB / 256 KiB 片 ratio 扫描（off / 0.5 / 0.5+max64 / 1.0，各 2 轮）：差异约 ±2% 噪声内；max=64 无明确收益。
> - `BenchmarkInitialPickerThreshold`：absolute 1.3–1.5 ns/op，ratio/capped 3.8–4.3 ns/op，均 0 alloc；不需要做缓存实验。
> - 决策：库内默认保持 `ratio=0`、`max=0`（opt-in）；BreezeAgent 产品默认 `initial_picker_threshold_ratio=0.5`、`initial_picker_threshold_max=0`、`request_pipeline_enabled=true`。客户端校验 ratio ∈ [0,1]（含 NaN/Inf），负值在 Agent 侧归一化为 0 作为关闭哨兵。

## 配置与入口

`benchmark/swarm-peer/main.go` 从第一个位置参数读取完整的 peer JSON。以下是 `benchmark/swarm-reference/run.py` 生成的 `config-{idx}.json` 中要设置的字段（不是完整配置）：

```json
{"initial_picker_threshold":0,"initial_picker_threshold_ratio":0.05,"initial_picker_threshold_max":16}
```

按 `config.go`、`request-startup.go`，片数为 N，先取 `max(绝对值, ceil(N × ratio))`，再用正的 max 截断**最终值**（包括绝对值）；max=0 不限。ratio ∈ [0,1]，0 保留原绝对值行为。仅当阈值 T>0 且已校验完整片数 < T 时启用。

- `run.py` 只支持 `--initial-picker-threshold`，`series.py` 只提供对应的 `--right-initial-picker-threshold`；没有 ratio/max 参数，`BenchmarkSwarmTransfer` 也没有对应环境变量。固定 N 可用等效整数 T 初筛选片行为，不能据此衡量计算开销。
- 真正的比例组：后续在独立实验副本中给 `run.py` 的 Go `config` 字典写入上述两项，亦写入 manifest 的 `treatment` 和 Go `effective_engine_options`；按组调用 `run.py`，或补齐 `series.py` 右臂透传。保持场景不变，核对 `observations.tar.gz` 中各 peer 配置、二进制摘要及预期 T。不能事后改归档代替传参。
- 产品另验：`../BreezeAgent/internal/config/config.go` 将 ratio=0 回填为 0.5，负值归零；`internal/torrent/manager.go` 传递比例，未接 max。不要把 Agent 的 0 当库关闭组，也不要把有上限的结果直接套给产品。

## 第一轮：选比例

Linux，在 torrent 根目录执行（Python 需能导入 libtorrent）。示例为关闭对固定 4；每组用新名称。

```bash
LAB="$HOME/breeze-benchmark"; mkdir -p "$LAB"
GO=$(command -v go); export GOWORK=off
"$GO" build -o "$LAB/swarm-peer" ./benchmark/swarm-peer
python3 benchmark/swarm-reference/series.py --name picker-128-0v4 --pairs 5 \
  --left go --right go --right-initial-picker-threshold 4 -- \
  --go-peer "$LAB/swarm-peer" --go "$GO" --initial-picker-threshold 0 \
  --size 134217728 --piece-size 4194304 --timeout 240 --pipeline --drop-mutually-complete-peers
python3 benchmark/swarm-reference/analyze.py "$LAB/results"/picker-128-0v4-{left,right}-01
```

同机串行，交替 AB/BA；固定同一 Go 二进制、互异片 fixture、1 seed + 50 leecher、默认限速/拓扑、pipeline 开、prefer-partial 关、完成双方断连。每个场景内配对，不混用历史 retain 数据。

| 文件 / 片长 | N | 每组配对数 | 超时（秒） |
|---|---:|---:|---:|
| 128 MiB / 4 MiB | 32 | 5 | 240 |
| 512 MiB / 4 MiB | 128 | 3 | 600 |
| 1 GiB / 4 MiB | 256 | 3 | 900 |
| 512 MiB / 256 KiB | 2048 | 3 | 600 |

1. 对照关闭、固定 4；候选固定绝对值 0、max=0，只变 ratio：0.01、0.05、0.10、0.50。初筛合并同 T 组；小场景保留前两名，其他场景用真实 JSON 分别对两个基线复验。多片场景另配对同一比例 max=0 与 16，区分比例和截断收益。
2. 先报成功数/预期数、超时和 SHA；失败保留，不取成功子集。由 `result.json` 报完成 p50、t90、t100；由 `analyze.py` 的 `startup` 看首片、第四片、首次上传 p50/p90 和覆盖数（约秒级，缺失不补零）。同时看完成前上传、超额 payload、CPU 和峰值 RSS。
3. 预设门槛：逐场景报告每对 `候选/基线−1`、中位数和胜场。要求全员 SHA 通过，两种大文件场景 t100 对两基线均多数胜且中位改善 ≥5%，各场景 p50/t90/t100、超额流量及资源无明显回退（>5%；零基线看绝对增量）。接近时优先较小比例，结果分歧补到至少 5 对；仍不稳、仅小文件获益或必须依赖未接入的上限时，不改比例默认值。

## 第二轮：是否缓存

`BenchmarkInitialPickerThreshold` 当前只测实时计算，没有缓存开关。先测 live；仅当实际请求路径 CPU profile 显示阈值计算占比可观时，再制作只改缓存的独立版本。在两个版本根目录分别执行（`rev` 改为 `cache`），同机同工具链，确认输出包含目标子项：

```bash
rev=live
GOWORK=off go test -run '^$' -bench '^BenchmarkInitialPickerThreshold$' -benchmem -count=10 . > "$LAB/$rev.txt"
# 两份结果齐备且已安装 benchstat 后
benchstat "$LAB/live.txt" "$LAB/cache.txt"
```

- 比较 ns/op、B/op、allocs/op。两版分别构建 peer，用 `series.py --left go --right go --right-go-peer "$LAB/swarm-peer-cache"`（其余同上，去掉右臂阈值覆盖），两臂传完全相同的真实配置。复验关闭组、入选比例及多片场景。仅在微测稳定加速、无新增分配、端到端 CPU 或 t100 配对中位改善 ≥5% 且通过上述回退检查时采用缓存；仅省几纳秒则保留实时计算。
- 只按 Torrent 缓存 T，不缓存是否处于启动期。元数据未到时走实时路径，不固化 N=0；在 `torrent.go` 的 `setInfo` 确定 `_numPieces` 后、初始化选片前按原同步规则计算。片数或三项配置改变须同步重算或失效，销毁随 Torrent 释放；不能保证失效则不缓存。
- 用实时结果作逐例对照：延迟元数据、零片、比例 0/1、100×0.07、绝对值超过上限、恢复时已达 T、丢片回退和再次跨界。保持双向刷新已登记排序键及在途请求计数；另跑 `go test -race -run 'TestStartupPicker|TestClientInvalidInitialPickerThresholdRatio' .`，不与计时并行。
