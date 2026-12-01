# 稀少做种者场景的对照设计

目标是 1 seed + 50 leecher、1 GiB 文件下的二次分发效率，最终要求同条件重复测量的 t90/t100 接近 libtorrent（目标差距不超过 5%），并且所有下载者完成且文件正确。

本轮采用独立进程的库机制对照：统一编排放在 torrent `benchmark/swarm-reference`，独立 Go peer 放在 `benchmark/swarm-peer`，只使用公开 API。Agent 旧脚本的现有未提交删除保留。两臂使用相同 fixture、TCP loopback、连接候选图、两秒重注入周期、启动屏障、上传限速和结束信号。完成的 peer 留在 swarm 内继续上传。结果明确记录实现及版本，场景身份不包含实现，配置消融另外标记。libtorrent 固定 devbox 已安装的 2.0.8.0；之前计划的 RC_2_1 尚未落实，不再混用。

其他路径：继续用进程内 Go 对比独立 libtorrent 最便宜，但混入调度/进程差异；直接从 Hub 产品耗时推断库差距不成立。Swarm Lab 保留为产品路径验证，不再承担隔离库行为的职责。

先修失败入分母、统一结束窗口上传量、每秒 complete/partial/hash/连接和主机资源采样，再做 128 MiB 筛选及 1 GiB 确认。文件大小和 piece 大小分别固定；默认 4 MiB piece、30 连接、16 槽、seed 12,500,000 B/s、leecher 2,500,000 B/s。loopback 无整形先验证流程；RTT/loss 结果必须另外标记且确认真实接口。短测试只能诊断，不能证明大种 parity。

实现选择由代理负责。不开启 BreezeAgent 生产默认值，不 push，不触碰用户现有改动。仅清理可确认为本次/历史 swarm 实验的临时目录和容器，不干扰 devbox 其他服务。每轮用独立临时目录，退出也写失败并清理，仅保留脚本、结果 JSON、中文结论。
