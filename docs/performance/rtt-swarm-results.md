# User-Space RTT Swarm Results

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Harness commit: `7443ac9d`

## Shaping Method

The benchmark can now approximate RTT without Windows network shaping or UAC.
When `TORRENT_SWARM_RTT_MILLISECONDS` is set, outgoing TCP connections use a
test-only dialer that sleeps for half the configured RTT before each Read and
Write.

This is useful for control-plane behavior such as handshakes, unchoking, request
windows, and peer-state recovery. It is not a packet-level TCP emulator: fixed
per-syscall sleeps distort batching and should not be used for final large-file
throughput claims.

## Small Production Matrix

Scenario:

- 1 seed and 50 leechers;
- 4 MiB payload and 256 KiB pieces;
- 50 ms user-space RTT;
- production connection limits;
- 16-slot upload choker unless noted;
- two optimistic slots and one-second rotation;
- five attempts per configuration.

| Configuration | Success | t100 min | t100 median | t100 max | Gini |
| --- | ---: | ---: | ---: | ---: | ---: |
| 16 slots, no recovery | 5/5 | 4.60 s | 7.80 s | 8.80 s | 0.23 |
| 16 slots, 5-second recovery | 5/5 | 4.85 s | 6.73 s | 7.66 s | 0.21 |
| 16 slots, 10-second recovery | 5/5 | 4.56 s | 5.08 s | 8.96 s | 0.14 |
| 8 slots, 5-second recovery | 5/5 | 3.51 s | 5.77 s | 6.59 s | 0.14 |
| 8 slots, 10-second recovery | 5/5 | 4.23 s | 7.12 s | 9.88 s | 0.19 |

The sample variance is too high to select a winner from t100 alone. Every
configuration completed all attempts. Sixteen slots with 10-second recovery had
the best median, while eight slots with five-second recovery had the best worst
case. No request-stall cancellations occurred in any RTT run.

## Request Pipeline

The default adaptive request pipeline was worse on the small RTT matrix:

- 2 to 64 requests, two-second queue: t100 median 6.54 s, max 11.03 s;
- 2 to 16 requests, 500 ms queue: t100 median 5.84 s, max 6.53 s;
- swarm upload ratio rose from about 1.05 to 1.10 in the tuned pipeline run.

The conservative pipeline is more stable than the default, but neither is a
clear improvement over no pipeline in this fixture.

## Rate and Queue-Time Revision

Date: 2026-12-01

The pipeline now uses an eight-second useful-data rate window instead of the
lifetime average. Peers without recent traffic use the swarm's recent peer-rate
average; after 30 seconds of idleness they fall back to their observed peak.
The same estimates produce a per-peer queue-time ETA used for candidate ordering
and work stealing while `RequestPipeline.Enabled` is true.

A Windows loopback `128 MiB x 50` comparison used five measured executions per
arm with the upload choker at 16 slots and no external bandwidth limits. The
first benchmark warm-up sample was excluded from medians:

| Pipeline | t50 | t90 | t100 | Gini |
| --- | ---: | ---: | ---: | ---: |
| disabled | 6.72 s | 7.67 s | 7.97 s | 0.19 |
| enabled, 2..64 requests / 2 s | 5.01 s | 6.54 s | 6.62 s | 0.17 |

The enabled pipeline reduced median t100 by about 17% in this fixture. The
sample is loopback-only and has no RTT/loss, so the next validation must repeat
it on Linux netem before treating the result as a production throughput claim.
A full-stack `128 MiB x 50` loopback comparison with the production Docker
topology measured `t50/t90/t100 = 29.94/32.64/32.93 s` with the pipeline
disabled and `30.06/32.65/32.98 s` with it enabled. Because the full-stack run
did not reproduce the in-process gain, the pipeline remains disabled by default
and enabled only for latency/loss experiments.

2026-12-01 测量修订：上述全栈单轮未保留完整镜像身份与功能生效证据，数值保留为历史观测，不能用于证明 pipeline 无效或已获得产品收益。新版独立进程对照与每次 build/镜像清单见 `libtorrent-parity-20261201.md`。loopback 与有 RTT/loss 的结果分开，默认继续 opt-in。

## Full Payload Diagnostic

A 128 MiB, 100 Mbps seed / 20 Mbps leecher, 50 ms RTT attempt did not finish
within five minutes. A diagnostic run stopped after 120 seconds with leecher 49
at zero bytes and three neighbors that also held zero pieces.

That result is not yet a production throughput conclusion because the fixed
per-Read/Write RTT approximation severely changes TCP batching. It does confirm
that bootstrap and connection-slot behavior remain sensitive under delayed
connection setup.

## Decision

Do not change production defaults from this RTT matrix.

The user-space dialer was superseded for final network conclusions by the Linux
packet-level netem runs in `linux-netem-results.md`.

Keep the user-space dialer for correlated control-plane tests. For final target
throughput, use packet-level shaping in a Linux CI runner or VM with
pre-authorized `sudo tc netem`, not Windows UAC-driven shaping.

Raw JSON is in `swarm-rtt-20261127.jsonl`.
